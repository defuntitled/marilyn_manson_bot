// Package ocr implements the existing asynchronous receipt-dissection API.
package ocr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"marilyn_manson_bot/internal/model"
)

// ErrInvalid indicates an unsuccessful result which another attempt cannot fix.
var ErrInvalid = errors.New("invalid OCR response or request")
var errTemporary = errors.New("OCR temporarily unavailable")

const maxBody = 1 << 20

type Client struct {
	base string
	http *http.Client
	poll time.Duration
}

func New(base string, poll, timeout time.Duration) *Client {
	// run_task is a GET with a side effect. Avoid transport replay on reused
	// connections and HTTP redirects that might submit a second job.
	return &Client{base: strings.TrimRight(base, "/"), poll: poll, http: &http.Client{
		Timeout: timeout, Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *Client) get(ctx context.Context, path, key, value string) ([]byte, int, error) {
	query := url.Values{key: []string{value}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path+"?"+query.Encode(), nil)
	if err != nil {
		return nil, 0, ErrInvalid
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, errTemporary
	}
	defer resp.Body.Close()
	code := resp.StatusCode
	if code == 429 || code >= 500 {
		return nil, code, errTemporary
	}
	if code != 200 && code != 202 {
		return nil, code, ErrInvalid
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, code, errTemporary
	}
	if len(body) > maxBody {
		return nil, code, ErrInvalid
	}
	return body, code, nil
}

// Recognize performs one submission. The worker supplies the deadline for the
// whole attempt. Transient poll failures keep polling the same task.
func (c *Client) Recognize(ctx context.Context, fileID string) ([]model.ReceiptItem, error) {
	body, code, err := c.get(ctx, "/run_task", "file_id", fileID)
	if err != nil {
		return nil, err
	}
	var id string
	if code != 200 || json.Unmarshal(body, &id) != nil || !digits(id) {
		return nil, ErrInvalid
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body, code, err = c.get(ctx, "/get_bill", "task_id", id)
		if errors.Is(err, ErrInvalid) {
			return nil, err
		}
		if err == nil && code == 200 {
			return decodeItems(body)
		}
		timer := time.NewTimer(c.poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func decodeItems(body []byte) ([]model.ReceiptItem, error) {
	if bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		return nil, errTemporary
	}
	var pairs [][]string
	if !utf8.Valid(body) || json.Unmarshal(body, &pairs) != nil || len(pairs) == 0 || len(pairs) > 500 {
		return nil, ErrInvalid
	}
	items := make([]model.ReceiptItem, 0, len(pairs))
	var total int64
	for _, p := range pairs {
		if len(p) != 2 || !digits(p[1]) {
			return nil, ErrInvalid
		}
		name := strings.TrimSpace(p[0])
		if name == "" || strings.ContainsRune(name, 0) || utf8.RuneCountInString(name) > 256 {
			return nil, ErrInvalid
		}
		rubles, err := strconv.ParseInt(p[1], 10, 64)
		if err != nil || rubles == 0 || rubles > (math.MaxInt64-total)/100 {
			return nil, ErrInvalid
		}
		price := rubles * 100
		items = append(items, model.ReceiptItem{Name: name, PriceMinor: price})
		total += price
	}
	return items, nil
}
