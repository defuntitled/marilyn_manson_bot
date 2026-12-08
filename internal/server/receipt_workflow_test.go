package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	tele "gopkg.in/telebot.v4"
	"marilyn_manson_bot/internal/model"
	"marilyn_manson_bot/internal/repository"
	"marilyn_manson_bot/pkg/ocr"
)

type receiptFixture struct {
	t     *testing.T
	ctx   context.Context
	pool  *pgxpool.Pool
	store *repository.Receipts
	owner int64
}

func fixture(t *testing.T) receiptFixture {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to use a disposable migrated database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	t.Cleanup(cancel)
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	f := receiptFixture{t: t, ctx: ctx, pool: pool, store: repository.NewReceipts(pool), owner: int64(uuid.New().ID()) + 100}
	t.Cleanup(func() {
		f.exec("DELETE FROM public.receipts WHERE owner_telegram_id IN ($1,$2)", f.owner, f.owner+1)
		f.exec("DELETE FROM public.debts WHERE collector_id IN ($1,$2)", f.owner, f.owner+1)
	})
	return f
}

func (f receiptFixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, q, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f receiptFixture) submit(n int) string {
	f.t.Helper()
	s := model.ReceiptSource{OwnerID: f.owner + int64(n), ChatID: -f.owner, MessageID: 50 + n, ThreadID: 4, FileID: fmt.Sprint("photo-", n)}
	if err := f.store.Submit(f.ctx, s); err != nil {
		f.t.Fatal(err)
	}
	list, err := f.store.List(f.ctx, s.OwnerID)
	if err != nil || len(list) != 1 {
		f.t.Fatal(list, err)
	}
	return list[0].ID
}

func (f receiptFixture) claim() *repository.ReceiptJob {
	f.t.Helper()
	j, err := f.store.Claim(f.ctx, time.Minute)
	if err != nil || j == nil {
		f.t.Fatal(j, err)
	}
	return j
}

func (f receiptFixture) get(id string, offset int64) *model.Receipt {
	f.t.Helper()
	r, err := f.store.Get(f.ctx, f.owner+offset, id)
	if err != nil || r == nil {
		f.t.Fatal(r, err)
	}
	return r
}

func TestReceiptTransactionsAndFencing(t *testing.T) {
	f := fixture(t)
	// A temporary trigger fails the job INSERT for this owner only.
	trigger := "reject_job_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	f.exec("CREATE FUNCTION " + trigger + "() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF EXISTS(SELECT 1 FROM public.receipts WHERE id=NEW.receipt_id AND owner_telegram_id=" + fmt.Sprint(f.owner) + ") THEN RAISE EXCEPTION 'fixture failure'; END IF; RETURN NEW; END; $$")
	t.Cleanup(func() { f.exec("DROP FUNCTION IF EXISTS " + trigger + "() CASCADE") })
	f.exec("CREATE TRIGGER " + trigger + " BEFORE INSERT ON public.receipt_jobs FOR EACH ROW EXECUTE FUNCTION " + trigger + "()")
	if err := f.store.Submit(f.ctx, model.ReceiptSource{OwnerID: f.owner, ChatID: f.owner, MessageID: 1, FileID: "x"}); err == nil {
		t.Fatal("missing enqueue rollback")
	}
	if rs, err := f.store.List(f.ctx, f.owner); err != nil || len(rs) != 0 {
		t.Fatal(rs, err)
	}
	f.exec("DROP TRIGGER " + trigger + " ON public.receipt_jobs")
	id := f.submit(0)
	if f.submit(0) != id {
		t.Fatal("duplicate receipt")
	}
	other := f.submit(1)
	first := f.claim()
	if first.ID != id {
		t.Fatal(first)
	}
	if j, err := f.store.Claim(f.ctx, time.Minute); j != nil || err != nil {
		t.Fatal("concurrent recognition", j, err)
	}
	f.exec("UPDATE public.receipt_jobs SET lease_until=now() WHERE receipt_id=$1", id)
	second := f.claim()
	if second.Attempt != 2 || second.ID != id {
		t.Fatal(second)
	}
	items := []model.ReceiptItem{{Name: "Чай", PriceMinor: 9000}}
	if err := f.store.Resolve(f.ctx, *first, items, "", false); err != nil {
		t.Fatal(err)
	}
	if r := f.get(id, 0); r.Status != "processing" {
		t.Fatal(r)
	}
	if err := f.store.Resolve(f.ctx, *second, append(items, model.ReceiptItem{Name: "bad", PriceMinor: -1}), "", false); err == nil {
		t.Fatal("expected rollback")
	}
	var count int
	if err := f.pool.QueryRow(f.ctx, "SELECT count(*) FROM public.receipt_items WHERE receipt_id=$1", id).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	for i := 0; i < 2; i++ {
		if err := f.store.Resolve(f.ctx, *second, items, "", false); err != nil {
			t.Fatal(err)
		}
	}
	if r := f.get(id, 0); r.Status != "recognized" || len(r.Items) != 1 {
		t.Fatal(r)
	}
	if r, err := f.store.Get(f.ctx, f.owner, other); r != nil || err != nil {
		t.Fatal("owner leak", r, err)
	}
	for attempt := 1; attempt <= 3; attempt++ {
		j := f.claim()
		if j.ID != other || j.Attempt != attempt {
			t.Fatal(j)
		}
		f.exec("UPDATE public.receipt_jobs SET lease_until=now() WHERE receipt_id=$1", other)
	}
	if j, err := f.store.Claim(f.ctx, time.Minute); j != nil || err != nil {
		t.Fatal(j, err)
	}
	if r := f.get(other, 1); r.Status != "failed" {
		t.Fatal(r)
	}
}

func TestRestartAndReusedOCRTaskID(t *testing.T) {
	f := fixture(t)
	a, b := f.submit(0), f.submit(1)
	attempt, cancel := context.WithCancel(f.ctx)
	defer cancel()
	firstOCR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/run_task" && r.URL.Query().Get("file_id") == "photo-0" {
			fmt.Fprint(w, `"0"`)
			return
		}
		if r.URL.Path != "/get_bill" || r.URL.Query().Get("task_id") != "0" {
			t.Error("unexpected request to first OCR process")
		}
		cancel()
		w.WriteHeader(202)
	}))
	newWorker := func(url string) receiptWorker {
		return receiptWorker{store: f.store, ocr: ocr.New(url, time.Millisecond, time.Second), timeout: 2 * time.Second}
	}
	w := newWorker(firstOCR.URL)
	_, err := w.recognize(attempt)
	firstOCR.Close()
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// The replacement OCR has lost all tasks and issues ID zero again.
	var starts []string
	secondOCR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/run_task" {
			id := len(starts)
			starts = append(starts, r.URL.Query().Get("file_id"))
			fmt.Fprintf(w, `"%d"`, id)
			return
		}
		id, err := strconv.Atoi(r.URL.Query().Get("task_id"))
		if err != nil || id < 0 || id >= len(starts) {
			t.Error("unknown task")
			w.WriteHeader(400)
			return
		}
		if id == 0 {
			fmt.Fprint(w, "null")
			return
		}
		json.NewEncoder(w).Encode([][]string{{starts[id], "10"}})
	}))
	defer secondOCR.Close()
	f.exec("UPDATE public.receipt_jobs SET lease_until=now() WHERE receipt_id=$1", a)
	w = newWorker(secondOCR.URL)
	if _, err := w.recognize(f.ctx); err != nil {
		t.Fatal(err)
	}
	if r := f.get(a, 0); r.Status != "pending" {
		t.Fatal(r)
	}
	// B runs during A's backoff.
	if _, err := w.recognize(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.exec("UPDATE public.receipt_jobs SET ready_at=now() WHERE receipt_id=$1", a)
	if _, err := w.recognize(f.ctx); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{a, b} {
		r := f.get(id, int64(i))
		if len(r.Items) != 1 || r.Items[0].Name != fmt.Sprint("photo-", i) {
			t.Fatal("mixed results", r)
		}
	}
	if strings.Join(starts, ",") != "photo-0,photo-1,photo-0" {
		t.Fatal(starts)
	}
}

func TestReceiptGroupDispatchAndDeliveryRecovery(t *testing.T) {
	f := fixture(t)
	var calls []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		calls = append(calls, strings.TrimPrefix(r.URL.Path, "/bottest/"))
		if req["chat_id"] != float64(-f.owner) {
			t.Error("wrong destination")
		}
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			if req["message_thread_id"] != float64(12) || req["reply_parameters"].(map[string]any)["message_id"] != float64(52) {
				t.Error("wrong thread or reply")
			}
		} else if req["message_id"] != float64(345) {
			t.Error("wrong edit")
		}
		fmt.Fprint(w, `{"ok":true,"result":{"message_id":345}}`)
	}))
	defer api.Close()
	bot, err := tele.NewBot(tele.Settings{URL: api.URL, Token: "test", Offline: true, Synchronous: true})
	if err != nil {
		t.Fatal(err)
	}
	bot.Me.Username = "bill_bot"
	RegisterReceipts(bot, f.store, true)
	m := groupMention()
	m.Chat.ID = -f.owner
	m.Sender.ID = f.owner
	for i := 0; i < 2; i++ {
		bot.ProcessUpdate(tele.Update{ID: 40, Message: m})
	}
	list, err := f.store.List(f.ctx, f.owner)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	id := list[0].ID
	job := f.claim()
	items := make([]model.ReceiptItem, 50)
	for i := range items {
		items[i] = model.ReceiptItem{Name: strings.Repeat("x", 130), PriceMinor: 100}
	}
	if err := f.store.Resolve(f.ctx, *job, items, "", false); err != nil {
		t.Fatal(err)
	}
	w := receiptWorker{store: f.store, telegram: bot}
	if worked, err := w.deliver(f.ctx); !worked || err != nil {
		t.Fatal(worked, err)
	}
	d, err := f.store.ClaimDelivery(f.ctx)
	if err != nil || !d.IsEdit() {
		t.Fatal(d, err)
	}
	if result := w.publish(*d); result.Failed {
		t.Fatal(result)
	}
	// Simulate the crash after edit and before recording its success.
	f.exec("UPDATE public.receipts SET deliver_at=now() WHERE id=$1", id)
	for i := 0; i < 10; i++ {
		worked, err := w.deliver(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !worked {
			break
		}
	}
	if worked, err := w.deliver(f.ctx); worked || err != nil {
		t.Fatal(worked, err)
	}
	if len(calls) < 4 || strings.Join(calls[:3], ",") != "sendMessage,editMessageText,editMessageText" || strings.Count(strings.Join(calls, ","), "editMessageText") != 2 {
		t.Fatal(calls)
	}
	// A direct delivery of the original photo reuses the mention's receipt.
	m.ReplyTo.Sender.ID = f.owner + 1
	bot.ProcessUpdate(tele.Update{ID: 41, Message: m.ReplyTo})
	if rs, err := f.store.List(f.ctx, f.owner+1); err != nil || len(rs) != 0 {
		t.Fatal(rs, err)
	}
	// A separate photo message with the same file starts a new receipt.
	m.ReplyTo.ID += 10
	// Losing the first response cannot trigger another acknowledgement.
	m.ID++
	m.Sender.ID++
	bot.ProcessUpdate(tele.Update{ID: 41, Message: m})
	otherReceipts, err := f.store.List(f.ctx, f.owner+1)
	if err != nil || len(otherReceipts) != 1 || otherReceipts[0].ID == id {
		t.Fatal(otherReceipts, err)
	}
	lost := otherReceipts[0].ID
	d, err = f.store.ClaimDelivery(f.ctx)
	if err != nil || !d.IsAck() {
		t.Fatal(d, err)
	}
	f.exec("UPDATE public.receipts SET deliver_at=now() WHERE id=$1", lost)
	if _, err := w.deliver(f.ctx); err != nil {
		t.Fatal(err)
	}
	job = f.claim()
	if job.ID != lost || job.FileID != m.ReplyTo.Photo.FileID {
		t.Fatal("the second request must reuse the same photo", job)
	}
	if err := f.store.Resolve(f.ctx, *job, items[:1], "", false); err != nil {
		t.Fatal(err)
	}
	if worked, err := w.deliver(f.ctx); worked || err != nil {
		t.Fatal(worked, err)
	}
	if r := f.get(lost, 1); r.Status != "recognized" {
		t.Fatal(r)
	}
}

func TestPrivateReceiptCommands(t *testing.T) {
	f := fixture(t)
	var replies []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
		}
		replies = append(replies, p.Text)
		fmt.Fprint(w, `{"ok":true,"result":{"message_id":88}}`)
	}))
	defer api.Close()
	bot, err := tele.NewBot(tele.Settings{URL: api.URL, Token: "test", Offline: true, Synchronous: true})
	if err != nil {
		t.Fatal(err)
	}
	bot.Me.Username = "bill_bot"
	register(bot, handlers{})
	RegisterReceipts(bot, f.store, true)
	send := func(chat *tele.Chat, owner int64, text string, photo *tele.Photo) {
		bot.ProcessUpdate(tele.Update{Message: &tele.Message{ID: 9, Chat: chat, Sender: &tele.User{ID: owner}, Text: text, Photo: photo}})
	}
	private := &tele.Chat{Type: tele.ChatPrivate, ID: f.owner}
	send(private, f.owner, "", &tele.Photo{File: tele.File{FileID: "my-file"}})
	job := f.claim()
	if job.FileID != "my-file" {
		t.Fatal(job)
	}
	if err := f.store.Resolve(f.ctx, *job, []model.ReceiptItem{{Name: "Хлеб", PriceMinor: 4500}}, "", false); err != nil {
		t.Fatal(err)
	}
	send(private, f.owner, "/receipt", nil)
	send(private, f.owner, "/receipt "+job.ID, nil)
	send(&tele.Chat{Type: tele.ChatPrivate, ID: f.owner + 1}, f.owner+1, "/receipt "+job.ID, nil)
	group := &tele.Chat{Type: tele.ChatGroup, ID: -f.owner}
	send(group, f.owner, "/receipt "+job.ID, nil)
	send(group, f.owner, "/hello", nil)
	if len(replies) != 5 || !strings.Contains(replies[0], job.ID) || !strings.Contains(replies[1], "Хлеб — 45 ₽") || replies[2] != "Чек не найден." || !strings.Contains(replies[3], "личном чате") || replies[4] != "Venom!" {
		t.Fatal(replies)
	}
}

func TestGroupFailureAfterAcknowledgement(t *testing.T) {
	f := fixture(t)
	var replies []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text string
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		replies = append(replies, req.Text)
		fmt.Fprint(w, `{"ok":true,"result":{"message_id":88}}`)
	}))
	defer api.Close()
	bot, err := tele.NewBot(tele.Settings{URL: api.URL, Token: "test", Offline: true, Synchronous: true})
	if err != nil {
		t.Fatal(err)
	}
	bot.Me.Username = "bill_bot"
	RegisterReceipts(bot, f.store, true)
	m := groupMention()
	m.Chat.Type, m.Chat.ID, m.Sender.ID, m.ThreadID = tele.ChatGroup, -f.owner, f.owner, 0
	bot.ProcessUpdate(tele.Update{Message: m})
	w := receiptWorker{store: f.store, telegram: bot}
	if worked, err := w.deliver(f.ctx); !worked || err != nil {
		t.Fatal(worked, err)
	}
	if worked, err := w.deliver(f.ctx); worked || err != nil {
		t.Fatal("sent final message before OCR finished", err)
	}
	if err := f.store.Resolve(f.ctx, *f.claim(), nil, "invalid_result", false); err != nil {
		t.Fatal(err)
	}
	if worked, err := w.deliver(f.ctx); !worked || err != nil {
		t.Fatal(worked, err)
	}
	if len(replies) != 2 || replies[0] != "идет распознавание" || !strings.Contains(replies[1], "не удалось распознать") || strings.Contains(replies[1], "invalid_result") {
		t.Fatal(replies)
	}
}

func TestSavedResultDeliveredWithOCRDisabled(t *testing.T) {
	f := fixture(t)
	id := f.submit(0)
	if err := f.store.Resolve(f.ctx, *f.claim(), []model.ReceiptItem{{Name: "Сок", PriceMinor: 6000}}, "", false); err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ok":true,"result":{"message_id":88}}`)
	}))
	defer api.Close()
	bot, err := tele.NewBot(tele.Settings{URL: api.URL, Token: "test", Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(f.ctx, 5*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		RunReceiptWorkers(ctx, f.store, nil, bot, 0, testLog{})
	}()
	defer func() { stop(); <-done }()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		var delivered bool
		err := f.pool.QueryRow(ctx, "SELECT delivery_state='done' AND bot_reply_message_id=88 FROM public.receipts WHERE id=$1", id).Scan(&delivered)
		if err != nil {
			t.Fatal(err)
		}
		if delivered {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("saved recognition was never delivered")
		case <-tick.C:
		}
	}
}
