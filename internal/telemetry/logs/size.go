package logs

import (
	"fmt"
	"math"
	"unicode/utf8"
)

// MessageSizer generates bounded UTF-8 byte lengths for synthetic messages.
type MessageSizer struct {
	minimum, maximum int
	distribution     string
	center           float64
	sigma            float64
}

// NewMessageSizer builds a constant, uniform or lognormal distribution.
// Lognormal uses a fixed sigma of one unless both mean and median are supplied.
func NewMessageSizer(distribution string, minimum, maximum, mean, median int) (MessageSizer, error) {
	if distribution == "" && minimum == 0 && maximum == 0 && mean == 0 && median == 0 {
		return MessageSizer{}, nil
	}
	if minimum <= 0 || maximum < minimum || mean < 0 || median < 0 {
		return MessageSizer{}, fmt.Errorf("invalid message size bounds")
	}
	s := MessageSizer{minimum: minimum, maximum: maximum, distribution: distribution, sigma: 1}
	switch distribution {
	case "constant":
		if minimum != maximum || mean != 0 || median != 0 {
			return MessageSizer{}, fmt.Errorf("constant message size requires equal bounds and no mean or median")
		}
	case "uniform":
		if mean != 0 || median != 0 {
			return MessageSizer{}, fmt.Errorf("uniform message size takes bounds only")
		}
	case "lognormal":
		if (mean == 0 && median == 0) || (mean != 0 && median != 0 && mean <= median) {
			return MessageSizer{}, fmt.Errorf("lognormal needs a positive mean or median, with mean greater than median if both are set")
		}
		switch {
		case mean != 0 && median != 0:
			s.center = math.Log(float64(median))
			s.sigma = math.Sqrt(2 * math.Log(float64(mean)/float64(median)))
		case median != 0:
			s.center = math.Log(float64(median))
		default:
			s.center = math.Log(float64(mean)) - 0.5
		}
	default:
		return MessageSizer{}, fmt.Errorf("unknown message size distribution %q", distribution)
	}
	return s, nil
}

// Size returns zero for the default message or a configured length by sequence.
func (s MessageSizer) Size(seed, sequence uint64) int {
	if s.minimum == s.maximum {
		return s.minimum
	}
	u := sequenceUnit(seed^0xe7037ed1a0b428db, sequence)
	if s.distribution == "uniform" {
		return s.minimum + min(s.maximum-s.minimum, int(u*float64(s.maximum-s.minimum+1)))
	}
	normal := math.Sqrt2 * math.Erfinv(2*u-1)
	size := math.Exp(s.center + s.sigma*normal)
	if size >= float64(s.maximum) {
		return s.maximum
	}
	return max(s.minimum, int(math.Round(size)))
}

// SizedMessage appends a valid UTF-8 message adjusted to the requested byte size.
func SizedMessage(dst []byte, message string, size int) []byte {
	const padding = " request context cached retry received service synthetic process queue "
	end := min(len(message), size)
	for end < len(message) && end > 0 && !utf8.RuneStart(message[end]) {
		end--
	}
	dst = append(dst, message[:end]...)
	for remaining := size - end; remaining > 0; {
		count := min(remaining, len(padding))
		dst = append(dst, padding[:count]...)
		remaining -= count
	}
	return dst
}
