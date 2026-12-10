package identity

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

const passwordMemory uint32 = 64 * 1024
const passwordIterations uint32 = 3
const passwordThreads uint8 = 2
const passwordWaitLimit = 2 * time.Second

var errPasswordWorkBusy = errors.New("password work is busy")

type passwordVerifier struct {
	slots   chan struct{}
	waiters chan struct{}
}

func newPasswordVerifier() *passwordVerifier {
	// An operator needs one expensive password operation at a time.
	return &passwordVerifier{slots: make(chan struct{}, 1), waiters: make(chan struct{}, 1)}
}
func (v *passwordVerifier) acquire(ctx context.Context) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	select {
	case v.slots <- struct{}{}:
		if e := ctx.Err(); e != nil {
			<-v.slots
			return e
		}
		return nil
	default:
	}
	select {
	case v.waiters <- struct{}{}:
		defer func() { <-v.waiters }()
	default:
		if e := ctx.Err(); e != nil {
			return e
		}
		return errPasswordWorkBusy
	}
	timer := time.NewTimer(passwordWaitLimit)
	defer timer.Stop()
	select {
	case v.slots <- struct{}{}:
		if e := ctx.Err(); e != nil {
			<-v.slots
			return e
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		if e := ctx.Err(); e != nil {
			return e
		}
		return errPasswordWorkBusy
	}
}
func (v *passwordVerifier) hash(ctx context.Context, password string) (string, error) {
	if e := v.acquire(ctx); e != nil {
		return "", e
	}
	defer v.release()
	salt := make([]byte, 16)
	if _, e := rand.Read(salt); e != nil {
		return "", e
	}
	key := argon2.IDKey([]byte(password), salt, passwordIterations, passwordMemory, passwordThreads, 32)
	if e := ctx.Err(); e != nil {
		return "", e
	}
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", passwordMemory, passwordIterations, passwordThreads, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

func (v *passwordVerifier) release() {
	// Each Argon2 invocation allocates 64 MiB. Serializing invocations alone
	// still permits the next allocation to overlap uncollected work buffers.
	// Collect while holding admission so the next operation can reuse those
	// pages, including initialization and password changes.
	runtime.GC()
	<-v.slots
}

var argonParameters = regexp.MustCompile(`^m=([0-9]+),t=([0-9]+),p=([0-9]+)$`)

func (v *passwordVerifier) verify(ctx context.Context, encoded, password string) (bool, error) {
	if len(encoded) > 256 || len(password) > 128 {
		return false, nil
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false, nil
	}
	matches := argonParameters.FindStringSubmatch(parts[3])
	if matches == nil {
		return false, nil
	}
	values := make([]uint64, 3)
	for i := range values {
		n, e := strconv.ParseUint(matches[i+1], 10, 32)
		if e != nil {
			return false, nil
		}
		values[i] = n
	}
	if values[0] < 16*1024 || values[0] > uint64(passwordMemory) || values[1] < 1 || values[1] > uint64(passwordIterations) || values[2] < 1 || values[2] > 4 {
		return false, nil
	}
	salt, e := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if e != nil || len(salt) < 16 || len(salt) > 32 {
		return false, nil
	}
	expected, e := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if e != nil || len(expected) != 32 {
		return false, nil
	}
	if e = v.acquire(ctx); e != nil {
		return false, e
	}
	defer v.release()
	actual := argon2.IDKey([]byte(password), salt, uint32(values[1]), uint32(values[0]), uint8(values[2]), 32)
	if e := ctx.Err(); e != nil {
		return false, e
	}
	return subtle.ConstantTimeCompare(actual, expected) == 1, nil
}
