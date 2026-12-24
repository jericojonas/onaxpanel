//go:build !linux

// Package sitefiles provides filesystem operations for panel-managed website files.
package sitefiles

import (
	"errors"
	"io"
)

var ErrFileTooLarge = errors.New("file exceeds upload limit")

func Put(root, name string, input io.Reader, maxBytes int64) error {
	return errors.New("safe uploads require Linux")
}
