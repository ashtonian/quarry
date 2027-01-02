//go:build unit

package quarryslog

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/ashtonian/quarry/observe"
)

// ticking is a clock that moves on 5ms at each reading.
func ticking() func() time.Time {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	now := func() time.Time {
		at = at.Add(5 * time.Millisecond)
		return at
	}
	return now
}

// logger writes JSON records without their time to the buffer.
func logger(level slog.Level) (*slog.Logger, *bytes.Buffer) {
	written := &bytes.Buffer{}
	handler := slog.NewJSONHandler(written, &slog.HandlerOptions{Level: level, ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if len(groups) == 0 && a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}})
	records := slog.New(handler)
	return records, written
}

func included() observe.Stage {
	stage := observe.Stage{
		Provider: "postgres", Table: "devices", Operation: observe.OperationList, Attempt: 1, Reader: true,
		StageDescription: observe.StageDescription{Name: observe.StageInclude, Relation: "tags", Params: []string{"string", "[]string"}},
	}
	return stage
}

func TestObserver_Records(t *testing.T) {
	const fields = `"provider":"postgres","table":"devices","operation":"list","stage":"include","relation":"tags","attempt":1,"reader":true,` +
		`"params":2,"param_types":["string","[]string"],"duration":5000000`
	for _, tt := range []struct {
		name  string
		opts  []Option
		stage observe.Stage
		end   observe.StageEnd
		want  string
	}{
		{
			"a success", nil, included(), observe.StageEnd{Rows: 3},
			`{"level":"DEBUG","msg":"quarry stage",` + fields + `,"rows":3,"outcome":"ok"}`,
		},
		{
			"a failure, with its error", nil, included(), observe.StageEnd{Err: errors.New("refused")},
			`{"level":"WARN","msg":"quarry stage",` + fields + `,"rows":0,"outcome":"error","error":"refused"}`,
		},
		{
			"a success at the caller's level", []Option{SuccessLevel(slog.LevelInfo)}, included(), observe.StageEnd{Rows: 3},
			`{"level":"INFO","msg":"quarry stage",` + fields + `,"rows":3,"outcome":"ok"}`,
		},
		{
			"a failure at the caller's level", []Option{FailureLevel(slog.LevelError)}, included(), observe.StageEnd{Err: context.Canceled},
			`{"level":"ERROR","msg":"quarry stage",` + fields + `,"rows":0,"outcome":"canceled","error":"context canceled"}`,
		},
		{
			"a zero stage", nil, observe.Stage{}, observe.StageEnd{},
			`{"level":"DEBUG","msg":"quarry stage","provider":"","operation":"","stage":"","attempt":0,"reader":false,"duration":5000000,"rows":0,"outcome":"ok"}`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			to, written := logger(slog.LevelDebug)
			o := New(to, append(tt.opts, Clock(ticking()))...)
			o.StageEnd(o.StageStart(t.Context(), tt.stage), tt.stage, tt.end)
			assert.JSONEq(t, tt.want, written.String())
			assert.Equal(t, 1, strings.Count(written.String(), "\n"), "one record")
		})
	}
}

func TestObserver_AStageItSawNoStartOfHasNoDuration(t *testing.T) {
	to, written := logger(slog.LevelDebug)
	other := New(to, Clock(ticking()))
	o := New(to, Clock(ticking()))
	o.StageEnd(other.StageStart(t.Context(), included()), included(), observe.StageEnd{})
	assert.NotContains(t, written.String(), `"duration"`, "another observer's start is not this one's")
	assert.Contains(t, written.String(), `"outcome":"ok"`)
}

func TestObserver_WritesNothingBelowTheHandlersLevel(t *testing.T) {
	to, written := logger(slog.LevelInfo)
	o := New(to)
	o.StageEnd(o.StageStart(t.Context(), included()), included(), observe.StageEnd{})
	assert.Empty(t, written.String())
}

func TestObserver_ListsTheFirstParameterTypesAlone(t *testing.T) {
	to, written := logger(slog.LevelDebug)
	o := New(to)
	stage := included()
	stage.Params = slices.Repeat([]string{"int64"}, 5000)
	o.StageEnd(o.StageStart(t.Context(), stage), stage, observe.StageEnd{})
	assert.Contains(t, written.String(), `"params":5000`)
	assert.Equal(t, MaxParamTypes, strings.Count(written.String(), `"int64"`))
}

func TestNew_ANilDependencyPanics(t *testing.T) {
	assert.PanicsWithValue(t, "quarryslog: nil logger", func() { New(nil) })
	to, _ := logger(slog.LevelDebug)
	assert.PanicsWithValue(t, "quarryslog: nil clock", func() { New(to, Clock(nil)) })
}
