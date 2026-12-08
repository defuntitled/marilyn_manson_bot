package model

// ReceiptSource identifies the Telegram request, including the topic for replies.
type ReceiptSource struct {
	OwnerID, ChatID     int64
	MessageID, ThreadID int
	FileID              string
}

type ReceiptItem struct {
	Name       string
	PriceMinor int64
}

type Receipt struct {
	ID, Status string
	ReceiptSource
	Items []ReceiptItem
}
