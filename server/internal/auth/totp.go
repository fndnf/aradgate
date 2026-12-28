package auth

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"time"
)

const (
	totpPeriod     = 30
	totpSecretSize = 20
	totpIssuer     = "AradGate"
)

type totpResult int

const (
	totpInvalid totpResult = iota
	totpReplayed
	totpOK
)

func TOTPCode(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(sha1.New, secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1_000_000)
}

func TOTPStep(t time.Time) int64 { return t.Unix() / totpPeriod }

func verifyTOTP(secret []byte, code string, now time.Time, lastStep int64) (int64, totpResult) {
	if len(code) != 6 {
		return 0, totpInvalid
	}
	result := totpInvalid
	for step := TOTPStep(now) - 1; step <= TOTPStep(now)+1; step++ {
		if subtle.ConstantTimeCompare([]byte(TOTPCode(secret, step)), []byte(code)) != 1 {
			continue
		}
		if step > lastStep {
			return step, totpOK
		}
		result = totpReplayed
	}
	return 0, result
}

func EncodeTOTPSecret(secret []byte) string {
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
}

func OTPAuthURI(username string, secret []byte) string {
	q := "secret=" + EncodeTOTPSecret(secret) + "&issuer=" + totpIssuer + "&algorithm=SHA1&digits=6&period=30"
	return "otpauth://totp/" + totpIssuer + ":" + url.PathEscape(username) + "?" + q
}
