package patch

import (
	"errors"

	"github.com/ashtonian/quarry/core"
)

// Codes returns the codes this package raises. It shares two with filter,
// since one limit bounds both: E2074 (core.CodeDepthExceeded) under
// ParserConfig.MaxDepth, which bounds filter nesting and patch pointer
// depth, and E2063 (core.CodeInputTooLarge) under MaxInputSize, which
// bounds filter and patch bodies.
func Codes() []core.Code {
	codes := []core.Code{
		core.CodeOpNotAllowed, core.CodeDepthExceeded, core.CodeTooManyOps, core.CodeInputTooLarge,
		core.CodeInvalidPatchOp, core.CodePatchFieldNotFound, core.CodePatchValueInvalid,
		core.CodePatchPolicyForbidden, core.CodePatchPolicyValue,
		core.CodeInvalidJSON,
		core.CodeRelationVerbNotAllowed, core.CodeRelationValueInvalid, core.CodeRelationPatchTooLarge,
		core.CodeTestOpSQL, core.CodeOpNotSQLCompilable,
	}
	return codes
}

// ErrRemoveNeedsNull is a field whose patch_ops name remove while its type
// holds no NULL (core.IsNullableType): a clear would have no value to write.
// GeneratePatchSchema wraps it with the field and its type.
var ErrRemoveNeedsNull = errors.New("patch operation remove requires a type that holds null")

// ErrSQLColumnMissing is a patch schema path, neither a relation nor a
// column, that an operation names: BuildPatchSQL cannot compile it and never
// uses the request's path as a SQL identifier. The schema is the server's,
// so it is no Error; give the path its SQLColumn.
var ErrSQLColumnMissing = errors.New("patch: the schema path has no SQL column")
