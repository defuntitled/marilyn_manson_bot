package ocr

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRecognitionProtocol(t *testing.T) {
	const file = "photo /?&+"
	polls := 0
	var last time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("wrong method")
		}
		switch r.URL.Path {
		case "/run_task":
			if r.URL.Query().Get("file_id") != file {
				t.Error("file ID changed")
			}
			fmt.Fprint(w, `"0"`)
		case "/get_bill":
			if r.URL.Query().Get("task_id") != "0" {
				t.Error("task ID changed")
			}
			if !last.IsZero() && time.Since(last) < time.Millisecond {
				t.Error("busy polling")
			}
			last = time.Now()
			polls++
			switch polls {
			case 1:
				w.WriteHeader(202)
			case 2:
				w.WriteHeader(503)
			case 3:
				w.WriteHeader(429)
			default:
				fmt.Fprint(w, `[["Паста","850"],["Чай","90"]]`)
			}
		default:
			t.Error("wrong endpoint")
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	items, err := New(server.URL, time.Millisecond, time.Second).Recognize(ctx, file)
	if err != nil || len(items) != 2 || items[0].Name != "Паста" || items[0].PriceMinor != 85000 || items[1].PriceMinor != 9000 {
		t.Fatal(items, err)
	}
}

func TestDeadlineAndCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/run_task" {
			fmt.Fprint(w, `"2"`)
			return
		}
		w.WriteHeader(202)
	}))
	defer server.Close()
	c := New(server.URL, time.Millisecond, time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Recognize(ctx, "a"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	if _, err := c.Recognize(ctx, "a"); err == nil {
		t.Fatal("cancellation ignored")
	}
}

func TestStartErrors(t *testing.T) {
	for _, tc := range []struct {
		code    int
		body    string
		invalid bool
	}{{400, "", true}, {422, "", true}, {429, "", false}, {500, "", false}, {200, `0`, true}, {200, `"oops"`, true}, {202, `"0"`, true}} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.code); fmt.Fprint(w, tc.body) }))
		_, err := New(s.URL, time.Millisecond, time.Second).Recognize(context.Background(), "a")
		s.Close()
		if err == nil || errors.Is(err, ErrInvalid) != tc.invalid {
			t.Errorf("%v: %v", tc, err)
		}
	}
}

func TestInvalidItems(t *testing.T) {
	for _, s := range []string{`[]`, `{}`, `bad`, `[["a","1"],["x","0"]]`, `[["x","-1"]]`, `[["x",1]]`, `[["x","1","2"]]`, `[[" ","1"]]`, `[["x","92233720368547759"]]`, `[["x","92233720368547758"],["y","1"]]`, `[["x","1.1"]]`} {
		if items, err := decodeItems([]byte(s)); items != nil || !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted %s", s)
		}
	}
	if _, err := decodeItems([]byte("null")); !errors.Is(err, errTemporary) {
		t.Fatal(err)
	}
}

func TestResponseLimits(t *testing.T) {
	for _, raw := range []string{
		"[[" + strconv.Quote(strings.Repeat("я", 257)) + ",\"2\"]]",
		"[" + strings.Repeat("[\"x\",\"1\"],", 500) + "[\"x\",\"1\"]]",
	} {
		if _, err := decodeItems([]byte(raw)); !errors.Is(err, ErrInvalid) {
			t.Fatal("oversized result accepted")
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/run_task" {
			fmt.Fprint(w, `"0"`)
			return
		}
		fmt.Fprint(w, strings.Repeat(" ", maxBody+1))
	}))
	defer server.Close()
	if _, err := New(server.URL, time.Millisecond, time.Second).Recognize(context.Background(), "file"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}
