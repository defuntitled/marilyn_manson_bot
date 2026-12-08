package model

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

var nickname = regexp.MustCompile(`^@[A-Za-z][A-Za-z0-9_]{0,31}$`)

func NormalizeNickname(label string) (string, bool) {
	if !nickname.MatchString(label) {
		return "", false
	}
	return strings.ToLower(label), true
}

type DebtStatus int

const (
	currency            = "RUB"
	active   DebtStatus = 1
	paid     DebtStatus = 2
)

func (ds DebtStatus) String() string {
	switch ds {
	case active:
		return "active"
	case paid:
		return "paid"
	default:
		return "venom"
	}
}

type DebtListEntry struct {
	Nickname     string
	Amount       int64
	Participants []int64
}

type CreditorBalance struct {
	CollectorID int64
	Amount      int64
}

type Debt struct {
	DebtId      string     `db:"debt_id" json:"debt_id"`
	Amount      int        `db:"amount" json:"amount"`
	Currency    string     `db:"currency" json:"currency"`
	DebtorId    string     `db:"debtor_id" json:"debtor_id"`
	CollectorId int64      `db:"collector_id" json:"collector_id"`
	Status      DebtStatus `db:"status" json:"status"`
	Version     int        `db:"version" json:"version"`
	CreatedTs   time.Time  `db:"created_ts" json:"created_ts"`
	UpdatedTs   time.Time  `db:"updated_ts" json:"updated_ts"`
}

func NewDebt(debtor_id string, collector_id int64, amount int) *Debt {
	return &Debt{
		DebtId:      uuid.New().String(),
		Amount:      amount,
		Currency:    currency,
		DebtorId:    debtor_id,
		CollectorId: collector_id,
		Status:      active,
		Version:     1,
		CreatedTs:   time.Now(),
		UpdatedTs:   time.Now(),
	}
}

var simpleDebtID = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)

// DeleteReference makes even a legacy free-form TEXT key usable as one
// Telegram command argument. New UUIDs and short legacy IDs stay readable.
func (d *Debt) DeleteReference() string {
	if simpleDebtID.MatchString(d.DebtId) {
		return d.DebtId
	}
	digest := sha256.Sum256([]byte(d.DebtId))
	return "~" + hex.EncodeToString(digest[:])
}

func (d *Debt) SetPaid() {
	d.Status = paid
}

func (d *Debt) AddAmount(am int) {
	d.Amount += am
}
