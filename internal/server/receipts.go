package server

import (
	"fmt"
	"strings"

	tele "gopkg.in/telebot.v4"
	"marilyn_manson_bot/internal/model"
)

// Telegram can also include a thread ID for an ordinary reply chain.
func receiptTopic(m *tele.Message) int {
	if m != nil && m.TopicMessage {
		return m.ThreadID
	}
	return 0
}

func replyInMessageThread(c tele.Context, text string, opts ...any) error {
	m := c.Message()
	if m.ThreadID != 0 && receiptTopic(m) == 0 {
		// Context.Reply would send the ordinary reply-chain ID as a forum topic.
		_, err := c.Bot().Reply(m, text, opts...)
		return err
	}
	return c.Reply(text, opts...)
}

func receiptSource(m *tele.Message, username string) (model.ReceiptSource, bool) {
	var src model.ReceiptSource
	if m == nil || m.Chat == nil || m.ID <= 0 || m.Sender == nil || m.Sender.ID <= 0 || m.Sender.IsBot || m.SenderChat != nil {
		return src, false
	}
	photo := m.Photo
	var photoMessageID int
	switch m.Chat.Type {
	case tele.ChatPrivate:
		if m.Sender.ID != m.Chat.ID {
			return src, false
		}
	case tele.ChatGroup, tele.ChatSuperGroup:
		if photo != nil {
			photoMessageID = m.ID
			break
		}
		if m.Text == "" || m.ReplyTo == nil || m.ReplyTo.ID <= 0 || m.ReplyTo.Chat == nil || m.ReplyTo.Chat.ID != m.Chat.ID || !mentions(m, username) {
			return src, false
		}
		photo = m.ReplyTo.Photo
		photoMessageID = m.ReplyTo.ID
	default:
		return src, false
	}
	if photo == nil || photo.FileID == "" {
		return src, false
	}
	return model.ReceiptSource{PhotoMessageID: photoMessageID, OwnerID: m.Sender.ID, ChatID: m.Chat.ID, MessageID: m.ID, ThreadID: receiptTopic(m), FileID: photo.FileID}, true
}

func mentions(m *tele.Message, username string) bool {
	for _, e := range m.Entities {
		if e.Type == tele.EntityMention && e.Offset >= 0 && e.Length > 0 && e.Offset <= len(m.Text) && e.Length <= len(m.Text)-e.Offset && strings.EqualFold(m.EntityText(e), "@"+username) {
			return true
		}
	}
	return false
}

func receiptStatus(s string) string {
	switch s {
	case "recognized":
		return "распознан"
	case "cancelled":
		return "отменён"
	case "failed":
		return "не удалось распознать"
	case "processing":
		return "обрабатывается"
	default:
		return "в очереди"
	}
}

// Version 3 persisted a page count only. Recover its cursor using the
// original text-only layout when resuming an already partly delivered receipt.
func legacyDeliveryOffset(r model.Receipt, parts int) int {
	size := units("Чек " + r.ID + " · " + receiptStatus(r.Status))
	for i, it := range r.Items {
		line := fmt.Sprintf("%d. %s — %s ₽", i+1, strings.Join(strings.Fields(it.Name), " "), rubles(it.PriceMinor))
		n := units(line)
		if size+1+n > 4096 {
			parts--
			if parts == 0 {
				return i
			}
			size = 0
		}
		if size > 0 {
			size++
		}
		size += n
	}
	return len(r.Items)
}

func rubles(minor int64) string {
	if minor%100 == 0 {
		return fmt.Sprintf("%d", minor/100)
	}
	return fmt.Sprintf("%d,%02d", minor/100, minor%100)
}

// Item names are bounded by the OCR decoder, so each line fits on its own.
func messageParts(lines []string) []string {
	var parts []string
	var b strings.Builder
	length := 0
	for _, line := range lines {
		n := units(line)
		if length != 0 && length+1+n > 4096 {
			parts = append(parts, b.String())
			b.Reset()
			length = 0
		}
		if length != 0 {
			b.WriteByte('\n')
			length++
		}
		b.WriteString(line)
		length += n
	}
	if b.Len() > 0 {
		parts = append(parts, b.String())
	}
	return parts
}
