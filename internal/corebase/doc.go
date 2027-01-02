// Package corebase holds what quarry's type model (quarry/core) and its
// rules for values (quarry/core/corevalue) both compute and neither declares
// a type for: decimal text arithmetic, and the reflection helpers and limits
// the two share. Nothing here names a type of the model. It imports
// quarry/rowtype, whose types HeldAsIs names, and quarry/internal/coretext,
// whose number grammar decimal text is read by, and nothing else of quarry.
package corebase
