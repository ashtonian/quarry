//go:build integration

// Package values holds the corpus's cases of the values a column holds:
// decimals, bytes, database enums, nullable wrappers, columns that take no
// NULL, columns that cannot hold a value, string literals, patterns and
// their lengths, and tables and columns named by reserved words.
package values

import (
	"github.com/ashtonian/quarry/core"
	"github.com/ashtonian/quarry/internal/corpus/kit"
	"github.com/ashtonian/quarry/patch"
)

// Cases are the cases of the corpus this package holds, grouped by the file
// that holds them.
func Cases() []kit.Case {
	cases := []kit.Case{
		{Name: "ByteColumns_StoreTheBytes", Covers: []kit.Capability{kit.Creates, kit.MergePatch, kit.Batches, kit.Upserts}, Run: byteColumnsStoreTheBytes},
		{Name: "ByteColumns_RefuseWhatHoldsNoBytes", Run: byteColumnsRefuseWhatHoldsNoBytes},

		{Name: "DecimalArithmetic_MatchesPostgreSQL", Only: []kit.Kind{kit.Postgres}, Run: decimalArithmeticMatchesPostgreSQL},

		{Name: "EnumKeys", Covers: []kit.Capability{kit.EnumColumns}, Run: enumKeys},
		{Name: "EnumColumns", Covers: []kit.Capability{kit.EnumColumns}, Run: enumColumns},

		{Name: "ReservedIdentifiers", Covers: []kit.Capability{kit.Search}, Run: reservedIdentifiers},

		{Name: "QuoteLiteral_ReadsAsItself", Run: quoteLiteralReadsAsItself},

		{Name: "NotNull_NamesTheMember", Run: notNullNamesTheMember},

		{Name: "ColumnRange_RefusesTheRequestsValue", Covers: []kit.Capability{kit.Creates, kit.MergePatch, kit.Batches, kit.Upserts}, Run: columnRangeRefusesTheRequestsValue},
		{Name: "ColumnRange_OfTheServersValue", Run: columnRangeOfTheServersValue},
		{Name: "ColumnRange_OfWhatAMemberLeadsTo", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: columnRangeOfWhatAMemberLeadsTo},
		{Name: "ColumnRange_OfAReal", Covers: []kit.Capability{kit.Creates, kit.MergePatch, kit.Batches, kit.Upserts}, Run: columnRangeOfAReal},
		{Name: "ColumnRange_CheckHoldsMaxlen", Run: columnRangeCheckHoldsMaxlen},
		{Name: "TimestampRange_AtTheEnd", Covers: []kit.Capability{kit.Creates, kit.Replaces, kit.MergePatch, kit.Batches, kit.Upserts}, Run: timestampRangeAtTheEnd},
		{Name: "ElementsOfEachArrayType", Covers: kit.FiltersOn(core.FieldTypeArray), Run: elementsOfEachArrayType},
		{Name: "ComparedRange_OfAFilter", Covers: kit.FiltersOn(core.FieldTypeInt), Run: comparedRangeOfAFilter},
		{Name: "ComparedRange_OfACursor", Run: comparedRangeOfACursor},
		{Name: "ComparedRange_OfAKey", Run: comparedRangeOfAKey},
		{Name: "ComparedRange_OfAKeyOfSeveral", Run: comparedRangeOfAKeyOfSeveral},
		{Name: "ComparedRange_OfAnOwner", Run: comparedRangeOfAnOwner},

		{Name: "GivenText_NotUTF8IsRefused", Run: givenTextNotUTF8IsRefused},

		{Name: "PointerCodecs_StoreWhatTheMethodWrites", Covers: []kit.Capability{kit.Creates, kit.Replaces, kit.MergePatch}, Run: pointerCodecsStoreWhatTheMethodWrites},

		{Name: "NullableWrappers_ServerWrites", Covers: []kit.Capability{kit.Creates, kit.Replaces, kit.MergePatch}, Run: nullableWrappersServerWrites},

		{Name: "PatternLength_AtTheBound", Covers: []kit.Capability{kit.FilterOn(core.FieldTypeString), kit.Search}, Run: patternLengthAtTheBound},
		{Name: "PatternLength_AtTheConfiguredMaximum", Only: []kit.Kind{kit.SQLite}, Run: patternLengthAtTheConfiguredMaximum},

		{Name: "IntervalStyles_ReadAlike", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: intervalStylesReadAlike},
		{Name: "TypedColumns_ReadAlike", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: typedColumnsReadAlike},

		{Name: "CivilDateSQL", Covers: []kit.Capability{kit.FilterOn(core.FieldTypeDate)}, Run: civilDateSQL},
		{Name: "DecimalSQL", Run: decimalSQL},
		{Name: "DecimalSQL_PostgresIsExact", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: decimalSQLPostgresIsExact},
		{Name: "ExactIntegers", Run: exactIntegers},
		{Name: "IntegersBeyondStorage", Covers: []kit.Capability{kit.FilterOn(core.FieldTypeInt), kit.MergePatch, kit.PatchOp(patch.PatchOpAdd), kit.PatchOp(patch.PatchOpArrayAppend)}, Run: integersBeyondStorage},
		{Name: "Float32FilterAndPatchSQLiteParity", Only: []kit.Kind{kit.SQLite}, Run: float32FilterAndPatchSQLiteParity},
		{Name: "Float32_SetMembersMatchEquality", Covers: kit.FiltersOn(core.FieldTypeFloat), Run: float32SetMembersMatchEquality},
		{Name: "RowContract", Run: rowContract},
		{Name: "SQLTextValuesSQL", Covers: kit.FiltersOn(core.FieldTypeTime, core.FieldTypeInterval, core.FieldTypeInet, core.FieldTypeCIDR, core.FieldTypeMACAddr), Run: sqlTextValuesSQL},
		{Name: "Sets_MatchAsEqualityMatches", Only: []kit.Kind{kit.Postgres, kit.Cockroach}, Run: setsMatchAsEqualityMatches},
		{Name: "Sets_MatchAsEqualityMatchesUnderAffinity", Only: []kit.Kind{kit.SQLite}, Run: setsMatchAsEqualityMatchesUnderAffinity},
		{Name: "Timestamps", Covers: []kit.Capability{kit.FilterOn(core.FieldTypeTimestamp)}, Run: timestamps},
		{Name: "TypedDocumentSQLiteParity", Only: []kit.Kind{kit.SQLite}, Run: typedDocumentSQLiteParity},
	}
	return cases
}
