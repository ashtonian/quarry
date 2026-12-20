// Package observe is what a quarry provider reports of each stage it runs:
// the statements a request sends and those that begin or settle a
// transaction or a savepoint. An application implements Observer for its
// logs, metrics and traces and gives it to the provider it opens
// (quarrysql.Observer, quarrypgx.Observer, quarrycrdb.Observer); the
// provider calls it with each Stage, the Operation and StageName it
// belongs to, and how it ended (StageEnd). The package depends on no other
// quarry package, so the provider contract (internal/backend), the
// providers and quarry share its types.
package observe
