// Package observertest holds quarry's observers (quarryslog, quarryprom,
// quarryotel) to its providers: they are told of the requests the corpus runs
// on SQLite and PostgreSQL, and what each logged, counted and traced is
// compared with the stages the provider reported. It is a module of its own, so
// neither the providers nor the observers require the others' libraries, and it
// is never published.
package observertest
