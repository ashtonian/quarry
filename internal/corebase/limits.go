package corebase

// StoredDocumentDepth is the deepest document every provider's database
// reads: SQLite's JSON functions refuse JSON nested more than 1,000 levels,
// while PostgreSQL's and CockroachDB's jsonb set no fixed depth.
const StoredDocumentDepth = 1000

// MaxDerefDepth bounds how many pointers and interfaces Follow follows, so
// one that holds itself (p := new(any); *p = p) cannot loop.
const MaxDerefDepth = 32
