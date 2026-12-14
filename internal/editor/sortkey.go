package editor

import (
	"errors"
	"math/big"
)

const base62Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

var base62Radix = big.NewInt(62)

func digitValue(b byte) int {
	switch {
	case b >= '0' && b <= '9':
		return int(b - '0')
	case b >= 'A' && b <= 'Z':
		return int(b-'A') + 10
	case b >= 'a' && b <= 'z':
		return int(b-'a') + 36
	default:
		return -1
	}
}

func digitsToBig(s string, n int) *big.Int {
	v := new(big.Int)
	for i := 0; i < n; i++ {
		v.Mul(v, base62Radix)
		if i < len(s) {
			if d := digitValue(s[i]); d >= 0 {
				v.Add(v, big.NewInt(int64(d)))
			}
		}
	}
	return v
}

func bigToKey(v *big.Int, n int) string {
	digits := make([]byte, n)
	cur := new(big.Int).Set(v)
	mod := new(big.Int)
	for i := n - 1; i >= 0; i-- {
		cur.DivMod(cur, base62Radix, mod)
		digits[i] = base62Alphabet[mod.Int64()]
	}
	end := n
	for end > 1 && digits[end-1] == '0' {
		end--
	}
	return string(digits[:end])
}

// Between returns a base62 fractional index strictly between a and b. An empty
// a means "before everything", an empty b means "after everything". Keys are
// compared bytewise (COLLATE "C" in SQL).
func Between(a, b string) (string, error) {
	if b != "" && a >= b {
		return "", errors.New("editor: sort key bounds are out of order")
	}
	if a == "" && b == "" {
		return "V", nil
	}
	for _, key := range []string{a, b} {
		for i := 0; i < len(key); i++ {
			if digitValue(key[i]) < 0 {
				return "", errors.New("editor: sort key contains an invalid character")
			}
		}
	}
	n := len(a)
	if len(b) > n {
		n = len(b)
	}
	n += 4
	for attempt := 0; attempt < 8; attempt++ {
		scale := new(big.Int).Exp(base62Radix, big.NewInt(int64(n)), nil)
		A := digitsToBig(a, n)
		B := digitsToBig(b, n)
		if b == "" {
			B = scale
		}
		M := new(big.Int).Add(A, B)
		M.Div(M, big.NewInt(2))
		if M.Cmp(A) <= 0 {
			M.Add(A, big.NewInt(1))
		}
		if M.Cmp(B) >= 0 || M.Cmp(scale) >= 0 {
			n += 4
			continue
		}
		key := bigToKey(M, n)
		if key > a && (b == "" || key < b) {
			return key, nil
		}
		n += 4
	}
	return "", errors.New("editor: cannot allocate sort key in range")
}

// BetweenMany distributes count keys between a and b using repeated midpoints.
func BetweenMany(a, b string, count int) ([]string, error) {
	if count <= 0 {
		return nil, nil
	}
	if count == 1 {
		key, err := Between(a, b)
		if err != nil {
			return nil, err
		}
		return []string{key}, nil
	}
	leftCount := count / 2
	rightCount := count - leftCount - 1
	mid, err := Between(a, b)
	if err != nil {
		return nil, err
	}
	left, err := BetweenMany(a, mid, leftCount)
	if err != nil {
		return nil, err
	}
	right, err := BetweenMany(mid, b, rightCount)
	if err != nil {
		return nil, err
	}
	out := append(left, mid)
	out = append(out, right...)
	return out, nil
}
