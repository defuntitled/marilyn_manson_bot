package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v4"
	"marilyn_manson_bot/internal/model"
)

type receiptUI struct {
	botID    int64
	username string
	key      []byte
}

func botReceiptUI(bot *tele.Bot) receiptUI {
	return receiptUI{botID: bot.Me.ID, username: bot.Me.Username, key: []byte(bot.Token)}
}

// Compact, authenticated tokens fit both Telegram's 64-byte callback limit
// and its 64-character start parameter. The payload is visible to the client.
func (ui receiptUI) seal(scope string, payload []byte) string {
	mac := hmac.New(sha256.New, ui.key)
	mac.Write([]byte(scope))
	mac.Write([]byte{0})
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(append(payload, mac.Sum(nil)[:16]...))
}
func (ui receiptUI) open(scope, token string, size int) ([]byte, bool) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != size+16 || len(ui.key) == 0 {
		return nil, false
	}
	payload := raw[:size:size]
	return payload, hmac.Equal([]byte(token), []byte(ui.seal(scope, payload)))
}

type receiptPageKey struct {
	receipt string
	part    int
	chat    int64
	thread  int
}

func (k receiptPageKey) scope() string {
	return fmt.Sprintf("item/%s/%d/%d/%d", k.receipt, k.part, k.chat, k.thread)
}
func (k receiptPageKey) header() string {
	return fmt.Sprintf("Чек %s · часть %d", k.receipt, k.part)
}
func messagePage(m *tele.Message) (receiptPageKey, bool) {
	if m == nil || m.Chat == nil {
		return receiptPageKey{}, false
	}
	header, _, _ := strings.Cut(m.Text, "\n")
	f := strings.Fields(header)
	if len(f) != 5 {
		return receiptPageKey{}, false
	}
	id, err := uuid.Parse(f[1])
	part, perr := strconv.Atoi(f[4])
	k := receiptPageKey{id.String(), part, m.Chat.ID, receiptTopic(m)}
	return k, err == nil && perr == nil && part > 0 && header == k.header()
}

type receiptButton struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}
type receiptKeyboard struct {
	Rows [][]receiptButton `json:"inline_keyboard"`
}
type receiptPage struct {
	text     string
	keyboard receiptKeyboard
	items    []string
}

func (p receiptPage) payload(chat int64) map[string]any {
	payload := map[string]any{"chat_id": chat, "text": p.text, "link_preview_options": map[string]bool{"is_disabled": true}}
	if len(p.keyboard.Rows) > 0 {
		payload["reply_markup"] = p.keyboard
	}
	return payload
}
func units(s string) int { return len(utf16.Encode([]rune(s))) }

func (ui receiptUI) pages(r model.Receipt, chat int64, thread int) []receiptPage {
	return ui.pagesFrom(r, chat, thread, 0, 1)
}

// The worker resumes from the last published item even if an edit has changed
// how many lines fit in the preceding messages.
func (ui receiptUI) pagesFrom(r model.Receipt, chat int64, thread, offset, part int) []receiptPage {
	key := receiptPageKey{r.ID, part, chat, thread}
	p := receiptPage{text: key.header() + "\n" + receiptStatus(r.Status)}
	if r.Status != "recognized" {
		return []receiptPage{p}
	}
	if part == 1 && r.OwnerID == r.ChatID && r.OwnerID == chat && len(ui.key) > 0 {
		if id, err := uuid.Parse(r.ID); err == nil {
			p.text += "\nСсылка для участников: https://t.me/" + ui.username + "?start=" + ui.seal("share", id[:])
		}
	}
	var parts []receiptPage
	var total int64
	textSize := units(p.text)
	keyboardSize := 0
	for i, it := range r.Items {
		total += it.PriceMinor
		if i < offset {
			continue
		}
		name := strings.Join(strings.Fields(it.Name), " ")
		price := rubles(it.PriceMinor) + " ₽"
		label := name + " — " + price
		buttonLabel := label
		if runes := []rune(name); len(runes) > 32 {
			buttonLabel = price + " · " + string(runes[:32]) + "…"
		}
		// A row carries a signed 48-byte payload plus its Telegram object fields.
		buttonSize := len(buttonLabel) + 48 + 32
		line := fmt.Sprintf("\n%d. %s", i+1, label)
		// Reserve room for the total. Count items even when a button is taken
		// so a choice cannot shift subsequent items to another page.
		if len(p.items) >= 100 || textSize+units(line)+40 > 4096 || keyboardSize+buttonSize > 3900 {
			parts = append(parts, p)
			key.part++
			p = receiptPage{text: key.header()}
			textSize = units(p.text)
			keyboardSize = 0
		}
		textSize += units(line)
		keyboardSize += buttonSize
		p.text += line
		p.items = append(p.items, it.ID)
		if it.ClaimedBy == 0 {
			id, err := uuid.Parse(it.ID)
			if err == nil && len(ui.key) > 0 {
				data := binary.BigEndian.AppendUint32(id[:], uint32(r.Revision))
				p.keyboard.Rows = append(p.keyboard.Rows, []receiptButton{{Text: buttonLabel, Data: ui.seal(key.scope(), data)}})
			}
		}
	}
	p.text += "\nИтого: " + rubles(total) + " ₽"
	return append(parts, p)
}

// Preserve the lines and ordering of this particular message, including
// forwarded-link views or pages sent before a correction changed pagination.
func (ui receiptUI) remainingButtons(m *tele.Message, key receiptPageKey, r model.Receipt) receiptKeyboard {
	markup := receiptKeyboard{Rows: [][]receiptButton{}}
	if m.ReplyMarkup == nil {
		return markup
	}
	free := make(map[string]bool, len(r.Items))
	for _, it := range r.Items {
		free[it.ID] = it.ClaimedBy == 0
	}
	for _, row := range m.ReplyMarkup.InlineKeyboard {
		for _, button := range row {
			data, ok := ui.open(key.scope(), button.Data, 20)
			if ok && free[uuid.UUID(data[:16]).String()] {
				markup.Rows = append(markup.Rows, []receiptButton{{Text: button.Text, Data: button.Data}})
			}
		}
	}
	return markup
}

func (ui receiptUI) reply(c tele.Context, r model.Receipt) error {
	m := c.Message()
	for _, p := range ui.pages(r, m.Chat.ID, receiptTopic(m)) {
		if err := sendReceiptPage(c.Bot(), m, p); err != nil {
			return err
		}
	}
	return nil
}
func sendReceiptPage(api telegramMethods, m *tele.Message, p receiptPage) error {
	payload := p.payload(m.Chat.ID)
	if topic := receiptTopic(m); topic != 0 {
		payload["message_thread_id"] = topic
	}
	payload["reply_parameters"] = map[string]int{"message_id": m.ID}
	_, err := api.Raw("sendMessage", payload)
	return err
}
