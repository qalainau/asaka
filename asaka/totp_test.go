package asaka

import (
	"encoding/base32"
	"testing"
)

func TestTOTPRFC6238(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	for _, v := range []struct {
		seconds int64
		code    string
	}{{59, "287082"}, {1111111109, "081804"}, {1111111111, "050471"}, {1234567890, "005924"}, {2000000000, "279037"}, {20000000000, "353130"}} {
		if got := totpCode(secret, v.seconds/30); got != v.code {
			t.Errorf("%d: got %s want %s", v.seconds, got, v.code)
		}
	}
}
