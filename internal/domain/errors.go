package domain

import "errors"

var (
	ErrNotFound            = errors.New("resource not found")
	ErrEmailAlreadyExists  = errors.New("email is already registered")
	ErrInvalidCredentials  = errors.New("invalid email or password")
	ErrInvalidToken        = errors.New("invalid or expired token")
	ErrAIWorkerUnavailable = errors.New("ai inference service unavailable")
)

