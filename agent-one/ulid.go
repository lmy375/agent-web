package agentone

import (
	"crypto/rand"
	"time"
)

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// NewClientMessageID returns a fresh ULID for a prompt's client_message_id.
func NewClientMessageID() string {
	var raw [16]byte
	now := time.Now().UnixMilli()
	raw[0] = byte(now >> 40)
	raw[1] = byte(now >> 32)
	raw[2] = byte(now >> 24)
	raw[3] = byte(now >> 16)
	raw[4] = byte(now >> 8)
	raw[5] = byte(now)
	_, _ = rand.Read(raw[6:])

	var out [26]byte
	for i := range out {
		var value byte
		for j := 0; j < 5; j++ {
			bitIndex := i*5 + j - 2
			if bitIndex < 0 {
				value <<= 1
				continue
			}
			bit := (raw[bitIndex/8] >> (7 - bitIndex%8)) & 1
			value = value<<1 | bit
		}
		out[i] = crockford[value]
	}
	return string(out[:])
}
