package protocol

import (
	"crypto/rand"
	"encoding/hex"
)

// NewID returns a random RFC 4122 version 4 UUID, usable as a thread id
// suffix, a client_message_id, or a Claude session id.
func NewID() string {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	raw[6] = raw[6]&0x0f | 0x40
	raw[8] = raw[8]&0x3f | 0x80
	hexed := hex.EncodeToString(raw)
	return hexed[0:8] + "-" + hexed[8:12] + "-" + hexed[12:16] + "-" + hexed[16:20] + "-" + hexed[20:]
}
