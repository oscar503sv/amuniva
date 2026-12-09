package password

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPHCRoundTrip(t *testing.T) {
	hasher := New()
	const secret = "fixture-password"
	first, err := hasher.Hash(t.Context(), secret)
	if err != nil {
		t.Fatal(err)
	}
	second, err := hasher.Hash(t.Context(), secret)
	if err != nil {
		t.Fatal(err)
	}
	if first == second || !strings.HasPrefix(first, "$argon2id$v=19$m=47104,t=1,p=1$") {
		t.Fatal("incorrect encoding or missing random salt")
	}
	if match, rehash, err := hasher.Verify(t.Context(), secret, first); err != nil || !match || rehash {
		t.Fatalf("correct password: match=%t rehash=%t err=%v", match, rehash, err)
	}
	if match, rehash, err := hasher.Verify(t.Context(), "fixture-wrong-password", first); err != nil || match || rehash {
		t.Fatalf("wrong password: match=%t rehash=%t err=%v", match, rehash, err)
	}
	var salt [saltSize]byte
	p := parameters{memory: 4096, iterations: 2, parallelism: 1}
	key, err := hasher.derive(t.Context(), secret, salt[:], p)
	if err != nil {
		t.Fatal(err)
	}
	old := fmt.Sprintf("$argon2id$v=19$m=4096,t=2,p=1$%s$%s", encoding.EncodeToString(salt[:]), encoding.EncodeToString(key))
	if match, rehash, err := hasher.Verify(t.Context(), secret, old); err != nil || !match || !rehash {
		t.Fatalf("old parameters: match=%t rehash=%t err=%v", match, rehash, err)
	}
}

func TestRejectMalformedPHC(t *testing.T) {
	const valid = "$argon2id$v=19$m=47104,t=1,p=1$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	for _, invalid := range []string{
		"", valid + "=", strings.Replace(valid, "v=19", "v=16", 1),
		strings.Replace(valid, "47104", "2147483647", 1), strings.Replace(valid, "t=1", "t=0", 1),
		strings.Replace(valid, "p=1", "p=0", 1), strings.Replace(valid, "m=47104", "47104", 1),
		strings.Replace(valid, "AAAAAAAAAAAAAAAAAAAAAA$", "bad$", 1),
	} {
		if _, _, _, err := parse(invalid); !errors.Is(err, ErrInvalidHash) {
			t.Fatal("accepted malformed PHC")
		}
	}
}

func TestHashWaitHonorsContext(t *testing.T) {
	hasher := New()
	if cap(hasher.slots) != 4 {
		t.Fatal("unexpected concurrency limit")
	}
	for range cap(hasher.slots) {
		hasher.slots <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := hasher.Hash(ctx, "fixture-password"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("hash did not respect its deadline: %v", err)
	}
}
