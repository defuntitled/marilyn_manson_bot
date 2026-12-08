package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"unicode/utf16"

	tele "gopkg.in/telebot.v4"
	"marilyn_manson_bot/internal/model"
	"marilyn_manson_bot/internal/repository"
)

func groupMention() *tele.Message {
	chat := &tele.Chat{Type: tele.ChatSuperGroup, ID: -100}
	return &tele.Message{ID: 52, TopicMessage: true, ThreadID: 12, Chat: chat, Sender: &tele.User{ID: 42}, Text: "🧾 @BILL_bot", Entities: tele.Entities{{Type: tele.EntityMention, Offset: 3, Length: 9}},
		ReplyTo: &tele.Message{ID: 51, Chat: chat, TopicMessage: true, ThreadID: 12, Sender: &tele.User{ID: 41}, Photo: &tele.Photo{File: tele.File{FileID: "file-a"}}}}
}

func TestReceiptSource(t *testing.T) {
	for _, kind := range []tele.ChatType{tele.ChatGroup, tele.ChatSuperGroup} {
		m := groupMention()
		m.Chat.Type = kind
		got, ok := receiptSource(m, "bill_bot")
		if !ok || got.OwnerID != 42 || got.FileID != "file-a" || got.MessageID != 52 || got.PhotoMessageID != 51 || got.ChatID != -100 || got.ThreadID != 12 {
			t.Fatal(got)
		}
		photo := m.ReplyTo
		direct, ok := receiptSource(photo, "bill_bot")
		if !ok || direct.OwnerID != 41 || direct.PhotoMessageID != got.PhotoMessageID {
			t.Fatal(direct)
		}
	}
	for name, edit := range map[string]func(*tele.Message){
		"no photo":      func(m *tele.Message) { m.ReplyTo.Photo = nil },
		"other bot":     func(m *tele.Message) { m.Text = "🧾 @CILL_bot" },
		"similar bot":   func(m *tele.Message) { m.Text += "2"; m.Entities[0].Length++ },
		"anonymous":     func(m *tele.Message) { m.SenderChat = m.Chat },
		"bot sender":    func(m *tele.Message) { m.Sender.IsBot = true },
		"channel":       func(m *tele.Message) { m.Chat.Type = tele.ChatChannel },
		"not an entity": func(m *tele.Message) { m.Entities = nil },
	} {
		t.Run(name, func(t *testing.T) {
			m := groupMention()
			edit(m)
			if _, ok := receiptSource(m, "bill_bot"); ok {
				t.Fatal("unexpected recognition")
			}
		})
	}
	m := groupMention().ReplyTo
	m.Chat = &tele.Chat{Type: tele.ChatPrivate, ID: m.Sender.ID}
	if s, ok := receiptSource(m, "bill_bot"); !ok || s.OwnerID != 41 {
		t.Fatal(s)
	}
}

type telegramCall struct {
	method  string
	payload map[string]any
}

type recordingTelegram struct {
	calls []telegramCall
	err   error
}

func (a *recordingTelegram) Raw(method string, payload interface{}) ([]byte, error) {
	a.calls = append(a.calls, telegramCall{method, payload.(map[string]any)})
	return []byte(`{"ok":true,"result":{"message_id":111}}`), a.err
}

func TestLongReceiptDelivery(t *testing.T) {
	api := &recordingTelegram{}
	w := receiptWorker{telegram: api}
	d := repository.Delivery{Receipt: model.Receipt{ID: "receipt", Status: "recognized", ReceiptSource: model.ReceiptSource{ChatID: -100, ThreadID: 7, MessageID: 42}}, ReplyID: 111}
	for i := 0; i < 80; i++ {
		d.Items = append(d.Items, model.ReceiptItem{Name: fmt.Sprintf("%02d-%s", i, strings.Repeat("🧾", 100)), PriceMinor: 100})
	}
	for {
		r := w.publish(d)
		if r.Failed {
			t.Fatal("failed delivery")
		}
		if r.Done {
			break
		}
		d.Part, d.Offset = r.NextPart, r.NextOffset
	}
	var texts []string
	for i, c := range api.calls {
		text := c.payload["text"].(string)
		texts = append(texts, text)
		if len(utf16.Encode([]rune(text))) > 4096 {
			t.Fatal("oversized message")
		}
		if i == 0 {
			if c.method != "editMessageText" || c.payload["message_id"] != 111 {
				t.Fatal(c)
			}
		} else if c.method != "sendMessage" || c.payload["message_thread_id"] != 7 {
			t.Fatal(c)
		}
	}
	joined := strings.Join(texts, "\n")
	if len(texts) < 2 || !strings.HasSuffix(joined, "Итого: 80 ₽") || strings.Count(joined, "Итого:") != 1 {
		t.Fatal("missing total")
	}
	for _, item := range d.Items {
		if strings.Count(joined, item.Name) != 1 {
			t.Fatal("missing or repeated row")
		}
	}
}

func TestReceiptDeliveryErrors(t *testing.T) {
	api := &recordingTelegram{err: errors.New("connection lost")}
	w := receiptWorker{telegram: api}
	d := repository.Delivery{Receipt: model.Receipt{Status: "failed"}}
	if !w.publish(d).Failed {
		t.Fatal("ambiguous send retried")
	}
	d.ReplyID = 1
	if w.publish(d).RetryAfter <= 0 {
		t.Fatal("edit not retried")
	}
	api.err = tele.ErrMessageNotModified
	if !w.publish(d).Done {
		t.Fatal("already edited")
	}
	api.err = tele.ErrNotFound
	if !w.publish(d).Failed {
		t.Fatal("deleted message retried")
	}
}

func TestRateLimitedReceiptSends(t *testing.T) {
	api := &recordingTelegram{err: tele.NewError(http.StatusTooManyRequests, "Too Many Requests")}
	w := receiptWorker{telegram: api}
	d := repository.Delivery{Receipt: model.Receipt{Status: "recognized", Items: make([]model.ReceiptItem, 40)}}
	for i := range d.Items {
		d.Items[i].Name = strings.Repeat("x", 200)
	}
	for _, step := range []struct{ reply, part int }{{0, 0}, {111, 1}} {
		d.ReplyID, d.Part = step.reply, step.part
		result := w.publish(d)
		if result.Failed || result.Done || result.RetryAfter <= 0 || result.NextPart != d.Part || result.ReplyID != d.ReplyID {
			t.Fatalf("rate-limited send at part %d: %+v", d.Part, result)
		}
	}
}

func TestGroupMessageJSON(t *testing.T) {
	var u tele.Update
	err := json.Unmarshal([]byte(`{"update_id":5,"message":{"message_id":2,"chat":{"type":"group","id":-15},"from":{"id":17},"text":"@bill_bot","entities":[{"type":"mention","offset":0,"length":9}],"reply_to_message":{"message_id":1,"chat":{"type":"group","id":-15},"photo":[{"file_id":"f","width":400,"height":300}]}}}`), &u)
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := receiptSource(u.Message, "bill_bot"); !ok || s.FileID != "f" {
		t.Fatal(s)
	}
}
