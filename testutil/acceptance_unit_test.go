package testutil

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/terraform/api"
)

func TestCheckGone(t *testing.T) {
	notFound := &api.Error{StatusCode: http.StatusNotFound}
	refused := &api.Error{StatusCode: http.StatusForbidden}

	tests := []struct {
		name    string
		answers []error // the last one repeats
		wantErr string
		wantGet int
	}{
		{name: "gone at once", answers: []error{notFound}, wantGet: 1},
		// A cached row outlives the delete until the notification resets it.
		{name: "gone after a stale read", answers: []error{nil, nil, notFound}, wantGet: 3},
		{name: "never gone", answers: []error{nil}, wantErr: "org 18 still exists"},
		{name: "other error", answers: []error{nil, refused}, wantErr: "checking org 18 after destroy", wantGet: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls int
			get := func(context.Context) error {
				i := min(calls, len(tt.answers)-1)
				calls++
				return tt.answers[i]
			}
			err := checkGone(context.Background(), "org 18", get, 50*time.Millisecond, time.Millisecond)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("checkGone: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("checkGone = %v, want an error containing %q", err, tt.wantErr)
			}
			if tt.wantGet != 0 && calls != tt.wantGet {
				t.Fatalf("get called %d times, want %d", calls, tt.wantGet)
			}
		})
	}
}

func TestCheckGoneStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := checkGone(ctx, "org 18", func(context.Context) error { return nil }, time.Hour, time.Hour)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("checkGone = %v, want context.Canceled", err)
	}
}
