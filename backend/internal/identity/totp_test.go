package identity

import "testing"

func TestRFC6238SixDigits(t *testing.T) {
	for timestamp, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037", 20000000000: "353130"} {
		if timeCode([]byte("12345678901234567890"), timestamp/30) != want {
			t.Fatalf("wrong RFC vector at %d", timestamp)
		}
	}
}
