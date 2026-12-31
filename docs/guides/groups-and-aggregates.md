# Groups and aggregates

A list groups and aggregates the rows it matches, for a dashboard's totals, a chart's series or a report's subtotals. Only the fields a resource declares for it take either:

```go
type Sale struct {
	ID     string          `json:"id"      db:"id"      quarry:"filter,sort"`
	Region string          `json:"region"  db:"region"  quarry:"filter,group"`
	Price  decimal.Decimal `json:"price"   db:"price"   quarry:"filter,group,aggregate" aggregate:"sum,avg"`
	SoldAt time.Time       `json:"sold_at" db:"sold_at" quarry:"filter,group,aggregate"`
}
```

```
GET /sales?group_by=region,sold_at:month&aggregate=price:sum,price:avg&group_sort=-price:sum&group_limit=20&page_size=0
```

```json
{
  "items": [],
  "page_info": {"has_next_page": false, "has_prev_page": false},
  "groups": {
    "items": [
      {"key": {"region": "eu", "sold_at:month": "2026-02-01T00:00:00.000000000Z"}, "count": 2,
       "values": {"price:sum": "10.75", "price:avg": "5.375"}}
    ],
    "truncated": false
  }
}
```

The groups come beside a page, or alone with `page_size=0`. A list body carries the same members, `group_by`, `aggregate` and `group_sort` as arrays and `group_limit` as a number; `ListInput` and `client.ListParams` have `GroupBy`, `Aggregate`, `GroupSort` and `GroupLimit`, and the TypeScript client `groupBy`, `aggregate`, `groupSort` and `groupLimit`. They are list parameters on every resource, so no flat filter or `AcceptParams` name is one of the four.

**Declaring.** `quarry:"group"` and `quarry:"aggregate"` go beside `filter`, as `facet` does (`quarryfield.Group()`, `quarryfield.Aggregate(...)` in code; `group` and `aggregate` among a JSON path's caps; `PathDecl.Group` and `PathDecl.Aggregates` per request).

- **Groupable** fields are columns and paths of a type every backend keys alike, the types a terms facet takes. A relation and an array are not grouped by: facet them.
- **Aggregatable** fields are numbers (`count`, `sum`, `avg`, `min`, `max`), dates and timestamps (`count`, `min`, `max`). The `aggregate` tag narrows the functions; `count` comes with any.
- **Refused at definition:** a capability the field's type does not take, a column no read of the resource selects (its groups would hand out the value), and a `float32` column on CockroachDB.
- **Elements** of an array of objects take neither.

**Parameters.**

| Parameter | Takes | Bound |
|---|---|---|
| `group_by` | Up to 3 terms (`filter.MaxGroupTerms`): a field, or a bucket of one | 3 |
| `aggregate` | `field:function` names | `quarry.MaxAggregates(n)`, 8 by default |
| `group_sort` | `count`, a term or an aggregate of the request; `-` for descending | the names requested |
| `group_limit` | The groups answered; more than the bound is the bound | `quarry.MaxGroups(n)`, 100 by default, which is also what no `group_limit` answers |

- **Buckets.** `field:hour`, `day`, `week`, `month`, `quarter` or `year` of a timestamp, and all but `hour` of a date, in UTC; a week starts on Monday (ISO 8601). `field:<width>` of a number is the greatest multiple of the width, a positive decimal, not above the value: `price:100`, `qty:5` (where -7 is in the bucket -10). A bucket with no row is not answered.
- **Without `group_by`**, the aggregates are one group of every matched row, its `key` empty, its `count` 0 when none matches. `group_sort` and `group_limit` need `group_by`.
- **Order.** Groups come in `group_sort`'s order, ties and an unsorted request in ascending order of the terms, NULL last either way. An average is ordered by its float64 quotient, on every engine, so averages that differ past its precision tie. `truncated` says the matched rows make more groups than were answered. There is no second page of groups and no condition on an aggregate: filter the rows, sort the groups.
- **Population.** The groups are of the rows the list matches: its filter and search, tenant or governance, policy and soft deletes, without its cursor, offset or page size. They are counted exactly, whatever `include_total` asks.
- **Values** are canonical text, as a facet bucket's key is, and `null` for NULL, NaN and the infinities; `count` is a number. A PostgreSQL or CockroachDB date of `infinity` or `-infinity` keeps that text, and has no calendar bucket (`null`). `values` is absent from a request with no aggregate.
- **Exact and alike on every engine.** A sum, a count, a minimum and a maximum are exact, a float added by its shortest text; an average is the sum over the count, rounded half away from zero to 16 digits after the point. SQLite's own `SUM` and `AVG` round to doubles, so its statements call [quarrysql's aggregates](../../quarrysql/README.md).
- **Cost.** Each term and aggregate costs one toward `MaxCost` beside the filter's conditions (E2061 past it). The database reads every matched row, whatever index the fields have, up to the resource's `quarry.MaxAggregatedRows` (100,000 by default) and one more. A list that matches more is refused with E2061 on `group_by`, or on `aggregate` without one, so its client narrows the filter ([what they cost](lists.md#cost-of-totals-and-facets)).
- **Refusals.** A field that is not groupable or aggregatable is E2071. A malformed term, a function the field does not take, a `group_sort` name the request does not compute and a request past a bound are E2067 on their parameter.

A grouped list runs one `GROUP BY` statement beside the page's (`quarryplan.ListPlan.Groups`, scanned by its `Scan`; the stage observer reports it as `observe.StageGroups`). The schema document marks each field `groupable` and `aggregates`, and its `list` states `max_groups`, `max_aggregates` and `max_aggregated_rows`.
