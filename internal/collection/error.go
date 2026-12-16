package collection

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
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

func (e *CollectionError) Error() string {
	if e == nil {
		return ""
	}
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.Cause)
	}
	return e.Message
}

func (e *CollectionError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

func NewError(kind ErrorKind, msg string, cause error) *CollectionError {
	return &CollectionError{Kind: kind, Message: msg, Cause: cause}
}

func HTTPError(platform string, statusCode int) *CollectionError {
	var kind ErrorKind
	switch {
	case statusCode == http.StatusUnauthorized:
		kind = ErrAuthentication
	case statusCode == http.StatusForbidden:
		kind = ErrForbidden
	case statusCode == http.StatusRequestTimeout:
		kind = ErrTimeout
	case statusCode == http.StatusTooManyRequests:
		kind = ErrRateLimited
	case statusCode >= 500:
		kind = ErrServer
	default:
		kind = ErrContract
	}
	return NewError(kind, fmt.Sprintf("%s request failed with HTTP %d.", platform, statusCode), nil)
}

func ClassifyRequestError(platform string, err error, parentCtx context.Context) *CollectionError {
	if err == nil {
		return nil
	}
	var ce *CollectionError
	if errors.As(err, &ce) {
		return ce
	}
	if errors.Is(err, context.DeadlineExceeded) || (errors.Is(err, context.Canceled) && parentCtx.Err() == nil) {
		return NewError(ErrTimeout, fmt.Sprintf("%s request timed out.", platform), err)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return NewError(ErrTimeout, fmt.Sprintf("%s request timed out.", platform), err)
	}
	var synErr *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &synErr) || errors.As(err, &typeErr) {
		return NewError(ErrContract, fmt.Sprintf("%s response contract was invalid.", platform), err)
	}
	return NewError(ErrNetwork, fmt.Sprintf("%s network request failed.", platform), err)
}
