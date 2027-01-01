package observe

import "context"

// multi is several observers as one.
type multi []Observer

// Multi is an observer that tells each of observers of every stage, in their
// order: its start, each with the context the one before returned, so the stage
// runs under what all of them added, and its end, each with that context. A nil
// one is left out, and none leaves a nil Observer, which a provider reports
// nothing to. One that panics, or returns a nil context, keeps the ones after
// it from being told, as it panics the request (Observer).
//
//	quarrypgx.Observer(observe.Multi(quarryotel.New(tracing), quarryslog.New(logger)))
//
// An observer that adds a span goes before one that logs, whose records then
// carry the stage's span.
func Multi(observers ...Observer) Observer {
	told := make([]Observer, 0, len(observers))
	for _, o := range observers {
		if o != nil {
			told = append(told, o)
		}
	}
	switch len(told) {
	case 0:
		return nil
	case 1:
		only := told[0]
		return only
	}
	all := multi(told)
	return all
}

func (m multi) StageStart(ctx context.Context, s Stage) context.Context {
	for _, o := range m {
		ctx = StartStage(ctx, o, s)
	}
	return ctx
}

func (m multi) StageEnd(ctx context.Context, s Stage, end StageEnd) {
	for _, o := range m {
		o.StageEnd(ctx, s, end)
	}
}
