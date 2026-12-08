package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tele "gopkg.in/telebot.v4"
	"marilyn_manson_bot/internal/model"
	"marilyn_manson_bot/internal/repository"
)

type testTelegram struct {
	receiptFixture
	bot      *tele.Bot
	worker   receiptWorker
	calls    []telegramCall
	failEdit bool
	profiles map[string]tele.Chat
}

func settlementBot(t *testing.T) *testTelegram {
	f := &testTelegram{receiptFixture: fixture(t)}
	f.registerBot(repository.NewDebtRepo(f.pool), true)
	return f
}

func (f *testTelegram) registerBot(debts repository.DebtRepository, receiptsEnabled bool) {
	t := f.t
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		method := strings.TrimPrefix(r.URL.Path, "/bottest/")
		f.calls = append(f.calls, telegramCall{method, req})
		if method == "getChat" {
			if profile, ok := f.profiles[req["chat_id"].(string)]; ok {
				if err := json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": profile}); err != nil {
					t.Error(err)
				}
			} else {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`)
			}
			return
		}
		if method == "editMessageReplyMarkup" && f.failEdit {
			f.failEdit = false
			w.WriteHeader(400)
			fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"Bad Request: message to edit not found"}`)
			return
		}
		if method == "answerCallbackQuery" {
			fmt.Fprint(w, `{"ok":true,"result":true}`)
			return
		}
		fmt.Fprint(w, `{"ok":true,"result":{"message_id":111}}`)
	}))
	t.Cleanup(api.Close)
	bot, err := tele.NewBot(tele.Settings{URL: api.URL, Token: "test", Offline: true, Synchronous: true, OnError: func(err error, c tele.Context) {
		if c.Callback() == nil {
			t.Error(err)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	bot.Me = &tele.User{ID: 91, Username: "bill_bot", IsBot: true}
	register(bot, handlers{repo: debts, log: testLog{}})
	RegisterReceipts(bot, f.store, receiptsEnabled)
	f.bot = bot
	f.worker = receiptWorker{store: f.store, telegram: bot, ui: botReceiptUI(bot)}
}
func (f *testTelegram) message(m *tele.Message) {
	f.calls = nil
	f.bot.ProcessUpdate(tele.Update{Message: m})
}
func (f *testTelegram) last(method string) map[string]any {
	f.t.Helper()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i].method == method {
			return f.calls[i].payload
		}
	}
	f.t.Fatalf("missing %s in %v", method, f.calls)
	return nil
}
func (f *testTelegram) command(m tele.Message, cmd string) string {
	f.t.Helper()
	m.Photo = nil
	m.Text = cmd
	f.message(&m)
	return f.last("sendMessage")["text"].(string)
}
func (f *testTelegram) result(m tele.Message, items []model.ReceiptItem) (string, map[string]any) {
	f.t.Helper()
	f.message(&m)
	j := f.claim()
	if err := f.store.Resolve(f.ctx, *j, items, "", false); err != nil {
		f.t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if ok, err := f.worker.deliver(f.ctx); err != nil || !ok {
			f.t.Fatal(ok, err)
		}
	}
	if f.last("sendMessage")["text"] != "идет распознавание" {
		f.t.Fatal(f.calls)
	}
	p := f.last("editMessageText")
	if p["message_id"] != float64(111) {
		f.t.Fatal(p)
	}
	return j.ID, p
}
func receiptChoice(t *testing.T, p map[string]any, idx int) (string, string) {
	t.Helper()
	rows := p["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
	b := rows[idx].([]any)[0].(map[string]any)
	token := b["callback_data"].(string)
	if len(token) > 64 || len(b) != 2 {
		t.Fatalf("invalid button %v", b)
	}
	return b["text"].(string), token
}
func (f *testTelegram) press(user *tele.User, m tele.Message, p map[string]any, token string) string {
	f.t.Helper()
	m.Photo = nil
	raw, err := json.Marshal(p["reply_markup"])
	if err != nil {
		f.t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &m.ReplyMarkup); err != nil {
		f.t.Fatal(err)
	}
	m.Text = p["text"].(string)
	m.Sender = f.bot.Me
	m.ID = 111
	m.Unixtime = 1720000000
	f.calls = nil
	f.bot.ProcessUpdate(tele.Update{Callback: &tele.Callback{ID: "click", Sender: user, Message: &m, Data: token}})
	return f.last("answerCallbackQuery")["text"].(string)
}
func TestReceiptSelectionWorkflow(t *testing.T) {
	f := settlementBot(t)
	a := &tele.User{ID: f.owner, Username: "Owner"}
	b := &tele.User{ID: f.owner + 1, Username: "Boris"}
	personal := tele.Message{ID: 11, Chat: &tele.Chat{Type: tele.ChatPrivate, ID: a.ID}, Sender: a, Photo: &tele.Photo{File: tele.File{FileID: "file"}}}
	guest := tele.Message{ID: 12, Chat: &tele.Chat{Type: tele.ChatPrivate, ID: b.ID}, Sender: b}
	group := personal
	group.Chat = &tele.Chat{Type: tele.ChatSuperGroup, ID: -a.ID}
	group.ThreadID = 19
	group.TopicMessage = true
	groupID, p := f.result(group, []model.ReceiptItem{{Name: "Чай", PriceMinor: 9000}})
	label, token := receiptChoice(t, p, 0)
	if label != "Чай — 90 ₽" {
		t.Fatal(label)
	}
	id, privatePage := f.result(personal, []model.ReceiptItem{{Name: "Хлеб", PriceMinor: 4000}})
	shareURL := func(s string) string {
		for _, word := range strings.Fields(s) {
			if payload, ok := strings.CutPrefix(word, "https://t.me/bill_bot?start="); ok {
				return payload
			}
		}
		t.Fatal("missing share link")
		return ""
	}
	link := shareURL(privatePage["text"].(string))
	if len(link) > 64 || shareURL(f.command(personal, "/receipt "+id)) != link {
		t.Fatal("link not recovered")
	}
	if got := f.command(guest, "/receipt "+id); got != "Чек не найден." {
		t.Fatal(got)
	}
	for _, bad := range []string{id, link + "x"} {
		if got := f.command(guest, "/start "+bad); !strings.Contains(got, "недействительна") {
			t.Fatal(got)
		}
	}
	f.command(guest, "/start "+link)
	shared := f.last("sendMessage")
	_, guestToken := receiptChoice(t, shared, 0)
	if got := f.command(personal, "/list"); got != "Долгов нет" {
		t.Fatal(got)
	}
	if got := f.press(b, guest, shared, token); got != "Кнопка недоступна" {
		t.Fatal(got)
	}
	if got := f.press(b, guest, shared, guestToken); got != "Записал" {
		t.Fatal(got)
	}
	if got := f.command(personal, "/add @boris 100"); got != "Записал" {
		t.Fatal(got)
	}
	f.failEdit = true
	if got := f.press(b, group, p, token); got != "Записал" {
		t.Fatal(got)
	}
	if got := f.press(b, group, p, token); !strings.Contains(got, "уже выбрана") {
		t.Fatal(got)
	}
	checkList := func(m tele.Message, cmd, amount string) {
		t.Helper()
		got := f.command(m, cmd)
		if !strings.Contains(got, fmt.Sprintf("tg://user?id=%d", b.ID)) || !strings.Contains(got, "@boris") || !strings.Contains(got, amount+" RUB") {
			t.Fatal(got)
		}
	}
	b.Username = "NewBoris"
	checkList(personal, "/list", "230")
	checkList(group, "/list@bill_bot", "90")
	if fmt.Sprint(f.last("sendMessage")["message_thread_id"]) != "19" {
		t.Fatal("wrong topic")
	}
	outsider := group
	outsider.Sender = b
	if got := f.command(outsider, "/list"); got != "Долгов нет" {
		t.Fatal(got)
	}
	if got := f.command(personal, "/cancel "+groupID); got != repository.ErrLocked.Error() {
		t.Fatal(got)
	}
	if got := f.command(personal, "/close @boris"); got != "Записал" {
		t.Fatal(got)
	}
	if got := f.press(b, group, p, token); !strings.Contains(got, "уже выбрана") {
		t.Fatal(got)
	}
	for _, m := range []tele.Message{group, personal} {
		if got := f.command(m, "/list"); got != "Долгов нет" {
			t.Fatal(got)
		}
	}
}

func TestLongDebtList(t *testing.T) {
	var entries []model.DebtListEntry
	for i := 1; i <= 200; i++ {
		entries = append(entries, model.DebtListEntry{Nickname: fmt.Sprintf("@user%d", i), Amount: int64(i), Participants: []int64{int64(i)}})
	}
	parts := debtListParts("Должны тебе:", entries)
	if len(parts) < 2 {
		t.Fatal("expected multiple messages")
	}
	for _, p := range parts {
		if len(p) > 4096 || strings.Count(p, "<a ") != strings.Count(p, "</a>") {
			t.Fatal("split mention or oversized part")
		}
	}
	if strings.Count(strings.Join(parts, ""), " RUB") != 200 {
		t.Fatal("lost list entries")
	}
}
func TestDeleteConfirmation(t *testing.T) {
	f := settlementBot(t)
	owner := tele.Message{ID: 1, Chat: &tele.Chat{Type: tele.ChatPrivate, ID: f.owner}, Sender: &tele.User{ID: f.owner}}
	if got := f.command(owner, "/add @alex 100"); got != "Записал" {
		t.Fatal(got)
	}
	prompt := f.command(owner, "/delete @alex")
	_, confirm, ok := strings.Cut(prompt, "Подтвердите: ")
	if !ok {
		t.Fatal(prompt)
	}
	if got := f.command(owner, "/list"); !strings.Contains(got, "100 RUB") {
		t.Fatal(got)
	}
	if got := f.command(owner, confirm); got != "Долг удалён" {
		t.Fatal(got)
	}
	if got := f.command(owner, "/list"); got != "Долгов нет" {
		t.Fatal(got)
	}
	for _, legacy := range []string{"active", "old debt with whitespace"} {
		f.exec("INSERT INTO debts VALUES ($1,1,'RUB','@alex',$2,1,now(),now(),1)", legacy+fmt.Sprint(f.owner), f.owner)
		prompt = f.command(owner, "/delete @alex")
		_, confirm, ok = strings.Cut(prompt, "Подтвердите: ")
		if !ok || f.command(owner, confirm) != "Долг удалён" {
			t.Fatal(prompt)
		}
	}
	for _, cmd := range []string{"/help", "/start"} {
		if got := f.command(owner, cmd); !strings.Contains(got, "/list") || !strings.Contains(got, "/item") {
			t.Fatal(got)
		}
	}
}

func TestDeliveryCursorSurvivesCorrection(t *testing.T) {
	f := settlementBot(t)
	user := &tele.User{ID: f.owner}
	group := tele.Message{ID: 40, Sender: user, Chat: &tele.Chat{Type: tele.ChatSuperGroup, ID: -f.owner}, ThreadID: 81, Photo: &tele.Photo{File: tele.File{FileID: "file"}}}
	items := make([]model.ReceiptItem, 110)
	for i := range items {
		items[i] = model.ReceiptItem{Name: fmt.Sprintf("Чай %d", i+1), PriceMinor: 9000}
	}
	id, p := f.result(group, items)
	seen := 0
	check := func(p map[string]any) {
		t.Helper()
		rows := p["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
		size := 0
		for i := range rows {
			label, token := receiptChoice(t, p, i)
			seen++
			if want := fmt.Sprintf("Чай %d — 90 ₽", seen); label != want {
				t.Fatalf("expected %s, got %s", want, label)
			}
			size += len(label) + len(token) + 32
		}
		if size > 4096 {
			t.Fatalf("keyboard uses %d bytes", size)
		}
		if _, ok := p["message_thread_id"]; ok {
			t.Fatal("ordinary reply chain used as forum topic")
		}
	}
	check(p)
	if err := f.store.CorrectItem(f.ctx, f.owner, id, 1, 100, strings.Repeat("Я", 255)); err != nil {
		t.Fatal(err)
	}
	var last map[string]any
	for {
		ok, err := f.worker.deliver(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		last = f.last("sendMessage")
		check(last)
	}
	if seen != len(items) {
		t.Fatal(seen)
	}
	// A supergroup reply chain can acquire a different thread ID on the bot message.
	group.ThreadID = 99
	_, token := receiptChoice(t, last, 0)
	if got := f.press(&tele.User{ID: f.owner + 1, Username: "guest"}, group, last, token); got != "Записал" {
		t.Fatal(got)
	}
	f.command(group, "/list")
	if _, ok := f.last("sendMessage")["message_thread_id"]; ok {
		t.Fatal("ordinary list reply used topic")
	}
}

func TestCorrectSecondPage(t *testing.T) {
	f := settlementBot(t)
	a := &tele.User{ID: f.owner}
	b := &tele.User{ID: f.owner + 1, Username: "Boris"}
	g := tele.Message{ID: 50, Chat: &tele.Chat{Type: tele.ChatSuperGroup, ID: -a.ID}, Sender: a, ThreadID: 4, TopicMessage: true, Photo: &tele.Photo{File: tele.File{FileID: "f"}}}
	dm := tele.Message{ID: 11, Chat: &tele.Chat{Type: tele.ChatPrivate, ID: a.ID}, Sender: a}
	items := make([]model.ReceiptItem, 101)
	for i := range items {
		items[i] = model.ReceiptItem{Name: "Чай", PriceMinor: 9000}
	}
	id, first := f.result(g, items)
	if ok, err := f.worker.deliver(f.ctx); err != nil || !ok {
		t.Fatal(ok, err)
	}
	second := f.last("sendMessage")
	_, old := receiptChoice(t, second, 0)
	var pos int
	for _, line := range strings.Split(second["text"].(string), "\n") {
		if _, err := fmt.Sscanf(line, "%d. ", &pos); err == nil {
			break
		}
	}
	if pos <= 1 {
		t.Fatal(second)
	}
	for {
		worked, err := f.worker.deliver(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !worked {
			break
		}
	}
	if got := f.press(b, g, first, old); got != "Кнопка недоступна" {
		t.Fatal(got)
	}
	another := g
	another.ID++
	_, other := f.result(another, items[:1])
	if got := f.press(b, g, other, old); got != "Кнопка недоступна" {
		t.Fatal(got)
	}
	badThread := g
	badThread.ThreadID++
	if got := f.press(b, badThread, second, old); got != "Кнопка недоступна" {
		t.Fatal(got)
	}
	if got := f.command(dm, fmt.Sprintf("/item %s %d 80 Кофе", id, pos)); !strings.Contains(got, "Итого: 9080 ₽") {
		t.Fatal(got)
	}
	if got := f.press(b, g, second, old); got != repository.ErrStale.Error() {
		t.Fatal(got)
	}
	fresh := f.last("sendMessage")
	label, newToken := receiptChoice(t, fresh, 0)
	if label != "Кофе — 80 ₽" || newToken == old {
		t.Fatal(label, newToken)
	}
	if got := f.command(g, "/list"); got != "Долгов нет" {
		t.Fatal(got)
	}
	if got := f.press(b, g, fresh, newToken); got != "Записал" {
		t.Fatal(got)
	}
	if got := f.command(g, "/list"); !strings.Contains(got, "80 RUB") {
		t.Fatal(got)
	}
}
