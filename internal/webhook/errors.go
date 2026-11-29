package webhook

import "errors"

// Sentinel errors distinguish exit conditions. Callers should use errors.Is.
var (
	ErrInvalid   = errors.New("invalid message")
	ErrConfig    = errors.New("configuration error")
	ErrRejected  = errors.New("discord rejected the message")
	ErrTransport = errors.New("discord request failed")
)
