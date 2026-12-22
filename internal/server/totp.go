package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Time-based one-time passwords (RFC 6238) with the settings every
// authenticator app assumes: SHA-1, 6 digits, 30 seconds.

const (
	totpPeriod        = 30
	recoveryCodeCount = 10
)

var base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

func newTOTPSecret() string {
	b := make([]byte, 20)
	rand.Read(b)
	return base32NoPad.EncodeToString(b)
}

func totpURI(secret, username string) string {
	q := url.Values{"secret": {secret}, "issuer": {"Jammy"}}
	return "otpauth://totp/" + url.PathEscape("Jammy:"+username) + "?" + q.Encode()
}

func totpCode(secret string, step int64) string {
	key, err := base32NoPad.DecodeString(secret)
	if err != nil {
		return ""
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", n%1_000_000)
}

// verifyTOTP allows one step of clock drift either way. It returns the step
// used, and refuses steps up to lastStep so that a code works only once.
func verifyTOTP(secret, code string, now time.Time, lastStep int64) (int64, bool) {
	code = strings.ReplaceAll(code, " ", "")
	step := now.Unix() / totpPeriod
	for _, s := range []int64{step - 1, step, step + 1} {
		want := totpCode(secret, s)
		if s > lastStep && want != "" && subtle.ConstantTimeCompare([]byte(code), []byte(want)) == 1 {
			return s, true
		}
	}
	return 0, false
}

// newRecoveryCodes returns codes to show once and the hashes to keep.
func newRecoveryCodes() (codes []string, hashes [][]byte) {
	for range recoveryCodeCount {
		b := make([]byte, 7)
		rand.Read(b)
		raw := strings.ToLower(base32NoPad.EncodeToString(b))[:10]
		codes = append(codes, raw[:5]+"-"+raw[5:])
		hashes = append(hashes, hashKey(raw))
	}
	return codes, hashes
}

func normalizeRecoveryCode(code string) string {
	return strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(code))
}
