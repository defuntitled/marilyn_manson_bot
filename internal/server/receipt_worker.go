package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	tele "gopkg.in/telebot.v4"
	"marilyn_manson_bot/internal/model"
	"marilyn_manson_bot/internal/repository"
	"marilyn_manson_bot/pkg/logger"
	"marilyn_manson_bot/pkg/ocr"
)

type recognizer interface {
	Recognize(context.Context, string) ([]model.ReceiptItem, error)
}

type telegramMethods interface {
	Raw(string, interface{}) ([]byte, error)
}

type receiptWorker struct {
	store    *repository.Receipts
	ocr      recognizer
	telegram telegramMethods
	timeout  time.Duration
	ui       receiptUI
}

func RunReceiptWorkers(ctx context.Context, store *repository.Receipts, client *ocr.Client, bot *tele.Bot, timeout time.Duration, log logger.Logger) {
	w := receiptWorker{store: store, ocr: client, telegram: bot, timeout: timeout, ui: botReceiptUI(bot)}
	steps := []func(context.Context) (bool, error){w.deliver}
	if client != nil {
		steps = append(steps, w.recognize)
	}
	var wg sync.WaitGroup
	for _, step := range steps {
		wg.Add(1)
		go func(step func(context.Context) (bool, error)) {
			defer wg.Done()
			for ctx.Err() == nil {
				worked, err := step(ctx)
				if err != nil && ctx.Err() == nil {
					log.Error("receipt worker operation failed", nil)
				}
				if worked && err == nil {
					continue
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(500 * time.Millisecond):
				}
			}
		}(step)
	}
	wg.Wait()
}

func (w receiptWorker) recognize(ctx context.Context) (bool, error) {
	// Start the local deadline before claiming, so it ends before the DB lease.
	attempt, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	job, err := w.store.Claim(attempt, w.timeout+30*time.Second)
	if err != nil || job == nil {
		return false, err
	}
	items, err := w.ocr.Recognize(attempt, job.FileID)
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	code := ""
	if err != nil {
		code = "ocr_unavailable"
		if errors.Is(err, ocr.ErrInvalid) {
			code = "invalid_result"
		}
	}
	return true, w.store.Resolve(ctx, *job, items, code, code == "ocr_unavailable")
}

func (w receiptWorker) deliver(ctx context.Context) (bool, error) {
	d, err := w.store.ClaimDelivery(ctx)
	if err != nil || d == nil {
		return false, err
	}
	result := w.publish(*d)
	return true, w.store.FinishDelivery(ctx, *d, result)
}

func (w receiptWorker) publish(d repository.Delivery) repository.DeliveryResult {
	result := repository.DeliveryResult{ReplyID: d.ReplyID, NextPart: d.Part, NextOffset: d.Offset}
	offset := d.Offset
	page := receiptPage{text: "идет распознавание"}
	var parts []receiptPage
	if !d.IsAck() {
		if d.Part > 0 && offset == 0 && d.Status == "recognized" {
			offset = legacyDeliveryOffset(d.Receipt, d.Part)
		}
		parts = w.ui.pagesFrom(d.Receipt, d.ChatID, d.ThreadID, offset, d.Part+1)
		page = parts[0]
	}
	method := "sendMessage"
	payload := page.payload(d.ChatID)
	if d.IsEdit() {
		method = "editMessageText"
		payload["message_id"] = d.ReplyID
	} else {
		payload["reply_parameters"] = map[string]int{"message_id": d.MessageID}
		if d.ThreadID != 0 {
			payload["message_thread_id"] = d.ThreadID
		}
	}
	body, err := w.telegram.Raw(method, payload)
	alreadyEdited := d.IsEdit() && (errors.Is(err, tele.ErrSameMessageContent) || errors.Is(err, tele.ErrMessageNotModified))
	if err != nil && !alreadyEdited {
		var flood tele.FloodError
		var apiErr *tele.Error
		hasCode := errors.As(err, &apiErr)
		switch {
		case errors.As(err, &flood):
			result.RetryAfter = max(time.Second, time.Duration(flood.RetryAfter)*time.Second)
		case hasCode && apiErr.Code == http.StatusTooManyRequests, d.IsEdit() && (!hasCode || apiErr.Code >= 500):
			result.RetryAfter = time.Second << min(d.Attempt, 3)
		default:
			result.Failed = true
		}
		return result
	}
	if !alreadyEdited {
		var reply struct {
			OK     bool `json:"ok"`
			Result struct {
				ID int `json:"message_id"`
			} `json:"result"`
		}
		if json.Unmarshal(body, &reply) != nil || !reply.OK || reply.Result.ID <= 0 || (d.IsEdit() && reply.Result.ID != d.ReplyID) {
			// A gateway can return a non-Telegram response. Only an edit
			// can be replayed safely after such an ambiguous result.
			if d.IsEdit() {
				result.RetryAfter = time.Second
			} else {
				result.Failed = true
			}
			return result
		}
		if d.IsAck() {
			result.ReplyID = reply.Result.ID
			return result
		}
	}
	result.NextPart++
	result.NextOffset = offset + len(page.items)
	result.Done = len(parts) == 1
	return result
}
