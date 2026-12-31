//go:build unit

package quarryslog_test

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/ashtonian/quarry/observe"
	"github.com/ashtonian/quarry/quarryslog"
)

// A provider is opened with the observer (quarrysql.Observer,
// quarrypgx.Observer, quarrycrdb.Observer), and tells it of each stage as here.
func ExampleNew() {
	handler := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug, ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}})
	start := time.Unix(0, 0)
	clock := func() time.Time { return start }
	observer := quarryslog.New(slog.New(handler), quarryslog.SuccessLevel(slog.LevelInfo), quarryslog.Clock(clock))

	stage := observe.Stage{
		Provider: "sqlite", Table: "devices", Operation: observe.OperationList, Attempt: 1,
		StageDescription: observe.DescribeStage(observe.StagePage, "", []any{"t1"}),
	}
	ctx := observer.StageStart(context.Background(), stage)
	observer.StageEnd(ctx, stage, observe.StageEnd{Rows: 25})
	// Output:
	// level=INFO msg="quarry stage" provider=sqlite table=devices operation=list stage=page attempt=1 reader=false params=1 param_types=[string] duration=0s rows=25 outcome=ok
}
