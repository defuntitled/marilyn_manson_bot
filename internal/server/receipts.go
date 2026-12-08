package server

import (
	"fmt"
	"strings"
	"unicode/utf16"

	tele "gopkg.in/telebot.v4"
	"marilyn_manson_bot/internal/model"
)

func receiptSource(m *tele.Message, username string) (model.ReceiptSource, bool) {
	var src model.ReceiptSource
	if m == nil || m.Chat == nil || m.ID <= 0 || m.Sender == nil || m.Sender.ID <= 0 || m.Sender.IsBot || m.SenderChat != nil {
		return src, false
	}
	photo := m.Photo
	switch m.Chat.Type {
	case tele.ChatPrivate:
		if m.Sender.ID != m.Chat.ID {
			return src, false
		}
	case tele.ChatGroup, tele.ChatSuperGroup:
		if m.Text == "" || m.ReplyTo == nil || m.ReplyTo.Chat == nil || m.ReplyTo.Chat.ID != m.Chat.ID || !mentions(m, username) {
			return src, false
		}
		photo = m.ReplyTo.Photo
	default:
		return src, false
	}
	if photo == nil || photo.FileID == "" {
		return src, false
	}
	return model.ReceiptSource{OwnerID: m.Sender.ID, ChatID: m.Chat.ID, MessageID: m.ID, ThreadID: m.ThreadID, FileID: photo.FileID}, true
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
	case "failed":
		return "не удалось распознать"
	case "processing":
		return "обрабатывается"
	default:
		return "в очереди"
	}
}

func receiptText(r model.Receipt) []string {
	lines := []string{"Чек " + r.ID + " · " + receiptStatus(r.Status)}
	if r.Status == "recognized" {
		var total int64
		for i, item := range r.Items {
			total += item.PriceMinor
			lines = append(lines, fmt.Sprintf("%d. %s — %s ₽", i+1, strings.Join(strings.Fields(item.Name), " "), rubles(item.PriceMinor)))
		}
		lines = append(lines, "Итого: "+rubles(total)+" ₽")
	}
	return messageParts(lines)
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
	units := 0
	for _, line := range lines {
		n := len(utf16.Encode([]rune(line)))
		if units != 0 && units+1+n > 4096 {
			parts = append(parts, b.String())
			b.Reset()
			units = 0
		}
		if units != 0 {
			b.WriteByte('\n')
			units++
		}
		b.WriteString(line)
		units += n
	}
	if b.Len() > 0 {
		parts = append(parts, b.String())
	}
	return parts
}
