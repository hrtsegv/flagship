package targeting

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"strconv"
)

// Rollout represents an optional whole percentage. Its zero value disables
// bucketing. A configured zero percent assigns all identified subjects false.
type Rollout struct {
	percent    int
	configured bool
}

func NewRollout(percent int) (Rollout, error) {
	if percent < 0 || percent > 100 {
		return Rollout{}, errors.New("rollout_percent must be an integer from 0 to 100")
	}
	return Rollout{percent: percent, configured: true}, nil
}

// Percent returns a copy of the configured percentage, or nil if absent.
func (r Rollout) Percent() *int {
	if !r.configured {
		return nil
	}
	return &r.percent
}

// Evaluate assigns identified subjects to stable buckets within a flag.
func (r Rollout) Evaluate(environment, flag, subject string, enabled bool) bool {
	if !r.configured || subject == "" {
		return enabled
	}
	if r.percent == 0 || r.percent == 100 {
		return r.percent == 100
	}
	return rolloutBucket(environment, flag, subject) < uint64(r.percent)
}

func rolloutBucket(environment, flag, subject string) uint64 {
	hash := sha256.New()
	hash.Write([]byte("flagship.rollout.v1\x00"))
	for _, part := range [...]string{environment, flag, subject} {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(part)))
		hash.Write(size[:])
		hash.Write([]byte(part))
	}
	var sum [sha256.Size]byte
	return binary.BigEndian.Uint64(hash.Sum(sum[:0])) % 100
}

func (r Rollout) MarshalJSON() ([]byte, error) {
	if !r.configured {
		return []byte("null"), nil
	}
	return strconv.AppendInt(nil, int64(r.percent), 10), nil
}

func (r *Rollout) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*r = Rollout{}
		return nil
	}
	percent, err := strconv.Atoi(string(data))
	if err != nil {
		return errors.New("rollout_percent must be an integer from 0 to 100 or null")
	}
	next, err := NewRollout(percent)
	if err != nil {
		return err
	}
	*r = next
	return nil
}
