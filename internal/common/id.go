package common

import (
	"crypto/rand"
	"encoding/hex"
)

func NewTaskID() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "ntf_" + hex.EncodeToString(buf), nil
}
