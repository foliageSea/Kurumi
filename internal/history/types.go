// Package history stores sanitized Kurumi operations and optional MCP screenshots.
package history

import (
	"time"

	"kurumi/internal/mcpserver"
)

type Options struct {
	Enabled, Screenshots              bool
	Days, MaxRows, ImageDays, ImageMB int
}

// Filter uses [From,To) Unix milliseconds. Zero bounds are unrestricted.
// Before and After are exclusive database row cursors.
type Filter struct {
	From, To               int64
	RunID, Query, Category string
	Before, After          int64
}

type Row struct {
	mcpserver.Operation
	Key   int64
	RunID string
}

type Page struct {
	Rows                   []Row
	Total, Failed, Running int
	Older, Newer           bool
}

type Stats struct {
	Records, Images     int
	ImageBytes, DBBytes int64
}

type Run struct {
	ID      string
	Started time.Time
}

type Frame struct {
	Op      mcpserver.Operation
	Message string
}
