package protocol

import "time"

// The hub stops replaying attempted effects before the daemon may evict
// their receipts. Both sides measure age locally, starting at admission.
const (
	EffectReplayWindow = 24 * time.Hour
	ReceiptLifetime    = 7 * 24 * time.Hour
)
