package apperr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
)

type ErrorKind string

const (
	ErrNetwork        ErrorKind = "Network"
	ErrServer         ErrorKind = "Server"
	ErrTimeout        ErrorKind = "Timeout"
	ErrAuthentication ErrorKind = "Authentication"
	ErrForbidden      ErrorKind = "Forbidden"
	ErrRateLimited    ErrorKind = "RateLimited"
	ErrContract       ErrorKind = "Contract"
	ErrDomain         ErrorKind = "Domain"
	ErrConfiguration  ErrorKind = "Configuration"
)

func (k ErrorKind) CanRetryImmediately() bool {
	return k == ErrNetwork || k == ErrServer || k == ErrTimeout
}

type CollectionError struct {
	Kind    ErrorKind
	Message string
	Cause   error
}

func (e *CollectionError) Unwrap() error { return e.Cause }
func (e *CollectionError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.Cause)
	}
	return e.Message
}

func New(kind ErrorKind, msg string, cause error) *CollectionError {
	return &CollectionError{Kind: kind, Message: msg, Cause: cause}
}

func HTTP(platform string, code int) *CollectionError {
	var kind ErrorKind
	switch {
	case code == 401:
		kind = ErrAuthentication
	case code == 403:
		kind = ErrForbidden
	case code == 408:
		kind = ErrTimeout
	case code == 429:
		kind = ErrRateLimited
	case code >= 500:
		kind = ErrServer
	default:
		kind = ErrContract
	}
	return New(kind, fmt.Sprintf("%s request failed with HTTP %d.", platform, code), nil)
}

func ClassifyRequest(platform string, err error, parentCtx context.Context) *CollectionError {
	var ce *CollectionError
	if err == nil || errors.As(err, &ce) {
		return ce
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.Is(err, context.Canceled) && parentCtx.Err() == nil) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return New(ErrTimeout, platform+" request timed out.", err)
	}
	var synErr *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &synErr) || errors.As(err, &typeErr) {
		return New(ErrContract, platform+" response contract was invalid.", err)
	}
	return New(ErrNetwork, platform+" network request failed.", err)
}
