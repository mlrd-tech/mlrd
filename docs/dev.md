# mlrd Development

mlrd is a ground-up, true clean room implementation of the [DynamoDB (DDB) protocol](https://docs.aws.amazon.com/amazondynamodb/latest/developerguide/Programming.LowLevelAPI.html) on SQL.
To clients, mlrd should be indistinguishable from DDB except noted "Technical Differences" (ops.md) or when explicitly configured differently (e.g. different limits).

## AI Code and Contributions

AI code and contributions are welcome when these two requirements are met:

1. Human review and signed git commit
2. Mostly AI written code marked `@AI`

As a database product, mlrd maintains an extremely high bar because the world relies on databases and yet almost no one ever questions (or even looks at) database results--they're simply presumed to be correct.
In a word, database are _foundational_.

## Code Style

- Follow _A Philosophy of Software Design_: narrow and deep interfaces/APIs
- Avoid small helper functions; prefer inline code especially when it's used in only one place
- Always test through public API (methods, fields, etc.), `package db_test` not `package db`
- Prefer end-to-end (full request) tests via `api` package
- Read down the left: normal and/or expected code flow keeps left (not indented)

## Testing

First install the duck pond: Docker containers with MySQL, DynamoDB Local, and more.

- Checkout the [duck pond](https://github.com/mlrd-tech/duck-pond)
- Run `podman compose up mysql dynamodb-local` for minimal testing

Create AWS profile `ddb_local` (uses DDB Local in duck pond):

```
[ddb_local]
aws_access_key_id = local
aws_secret_access_key = local
region = local
endpoint_url = http://127.0.0.1:8000
max_attempts = 1
```

Then in the `mlrd` repo root, run:

`go test -p=1 ./...`

Unit tests have scaffolding for parallel runs, but `-p=1` still required because cross-package races still exist.

## DynamoDB Local

Development relies on DDB Local (run in duck pond), however these are known differences with real DynamoDB:

- `UPDATED_OLD` and `UPDATED_NEW`: DDB Local returns full attribute (top-level and nested attributes) rather than only the updated attributes



## Item, Attribute, Value

```
"Price": {"N": "100"}
---------------------  ddb.Item: "item"
-------                  string: "attribute", "attribute name"
         ------------ ddb.Value: "value", "value pair"
          ---          ddb.Code: "code", "value code", "value type"
               -----        any: "real value"
```

In mlrd, an item is represented as map of attribute names to values.
A mlrd value (`ddb.Value`) is a pair: a DDB value code (N, S, and so on) and data (Go `any` type).

`foo` is an attribute _name_; `#f` is an attribute _alias_.
Attribute names are always the real, literal attribute name.
(Alias to name resolution happens in `ddb/parsePath`.)

## Paths

Path expressions are `string` or `[]expr.Token` after lexing.
String `sku[0].#p, qty` lexes to:

```
{
    {Path, "sku[0].#p"},
    {Comma, ","},
    {Path, "qty"},
}
```

Paths comprise two types of segments: _attribute segments_ (a-seg), and _list segments_ (l-seg).
`sku` is a single, top-level attribute segment; `sku[0].#p` comprises 3 segments:

- `sku` a-seg
- `[0]` l-seg
- `#p` a-seg (attribute alias)

When parsing paths, a-seg are prefixed with `.` and l-seg with `_` to disambiguate the string of a segment like "[0]".

Path expressions become path literals after interpolating attribute alias like `#p`:

- Expression: `sku[0].#p` (string or tokens)
- Literal: `sku[0].price` (all aliases replaced)


```
foo.bar.zed
-------      path prefix
        ---  path value (last/right-most segment)
```

In mlrd, paths are parsed to apply projections to SQL and handle nest-path logical in SQL.
A projection is a comma-separated set of paths.

## Standard Variable Names

| Var | Type | Notes |
|-----|------|-------|
| `jp` | `ddb.Path` -> `string` | JSON path, quoted and escaped for JSON and SQL |
| `rc` | `API.requestContext` | small highly optimized request context passed to handlers |
| `tableName` | string | DDB data table name that app specifies in requests; might differ from SQL table name |
| `tc` |`*config.Table` | table config (parsed YAML file) |
| `ti` | `API.tableInfo` | API top-level table struct |
| `td` | `db.Table` | low-level table descriptor |
| `tm`:| `*metrics.Recorder` | table metrics; always non-nil even if metrics disabled |

## Update Order

Because DDB updates reference _old_ item values, updates must be applied in this order on the _new_ item:

1. SET
2. ADD    (numbers and sets)
3. DELETE (value from set)
4. REMOVE (attributes and list elements)

Updates use only these JSON functions:

- `JSON_SET`
- `JSON_REMOVE`
- `JSON_MERGE_PATCH`
- `JSON_MERGE_PRESERVE`

## DDB Logic != SQL Logic

It's tempting to think that nothing (no condition) can be true for a non-existent item except that it doesn't exist.
But, surprisingly, `#a <> :v` is **TRUE** for a non-existent item.
In SQL, this would be a NULL comparison/result, but in DDB conditions are _always_ checked against an item.
If the item doesn't exist, then an empty item (`{}`) is used, and DDB treats `#a <> :v` as true against `{}`.

## Expression Parsing (No AST)

Writing a proper grammar and AST for DDB expressions was, of course, my first instinct.
But it turns out that all DDB condition syntax is incredibly simple and maps directly to SQL JSON functions.

## MySQL Secondary Indexes

```sql
KEY `idx_year` ((cast(json_unquote(json_extract(`item`,_utf8mb4'$.Year.N')) as decimal(36,10)))) USING BTREE
```

The N _value_ must be cast, too, else MySQL doesn't use the secondary index.

- Functional Index
  - Can't be used as covering index: VGC is _hidden_: `| !hidden!Year!0!0 | double          | YES  | MUL | NULL    | VIRTUAL GENERATED |`
  - Also requires casting left _and_ right operands in comparison, e.g. CAST(1981 AS DOUBLE) for some reason
- Virtual Generated Column (VGC)
  - Works but limited to 3072 bytes (dynamic/compressed row format), so: 3072-2048(pk)-1024(sk)=0 no space for covering index
  - Reduce pk or sk size and covering index works
0 Stored Generated Column (SGC)
  - All works, no apparent limitations

## Logical NOT

In DDB the condition `a = :v` is false if `a` doesn't exist in the item.
Then `NOT a = :v` is true because `NOT` flips false -> true.

In SQL `a = :v` is null which work without `NOT` because null is implicitly false and a `WHERE` clause matches _iff_ all conditions are explicitly true.
But `NOT a = :v` remains false because `NOT NULL` is still null--implicitly false.
Solution: `NOT IFNULL(a = :v, FALSE)`.
When the condition is true it's true, and when it's explicitly false it's false, and when it's null it's converted to explicit false.

Furthermore, `NOT` binds stronger than `AND` and `OR`, so `NOT a OR b` is really `NOT(a) OR b` but `NOT (a OR b)` negates the grouped expression.
Therefore, converting expressions to SQL must wrap `IFNULL` around only the conditions bound to the corresponding `NOT`.

## Charset and Collation

DDB is effectively case-sensitive because it does only byte-level comparison, i.e. binary collation.
Since cols are only varbinar and JSON is utf8mb4/ utf8mb4_bin, no issue on data access, but :s1 = :s2 (i.e two string literals) uses the connection collation,
which is utf8mb4_0900_ai_ci by default.
The best solution would utf8mb4_bin everywhere, but `JSON_VALUE` returns utf8mb4_0900_bin and that can't mix with utf8mb4_bin:

> Error 1267 (HY000): Illegal mix of collations (utf8mb4_0900_bin,COERCIBLE) and (utf8mb4_bin,COERCIBLE) for operation '='

"Fine, so use utf8mb4_0900_bin everywhere!" 
Weirdly, `->>` return utf8mb4_bin, so again: illegal mix of collations.

"_Fine_, so use utf8mb4_bin everywhere!"
Back to first problem: `JSON_VALUE` returns utf8mb4_0900_bin.

| Feature          | ->>         | JSON_VALUE()     |
|------------------|-------------|------------------|
| Collation        | utf8mb4_bin | utf8mb4_0900_bin |
| Pad Attribute    | PAD SPACE   | NO PAD           |
| Return Data Type | LONGTEXT    | VARCHAR(512)     |
| Indexability     | Must CAST   | Can use directly |

**CRITICAL**: Since `JSON_VALUE()` defaults to `VARCHAR(512)` that's far too small, values must always be `RETURNING CHAR`.

## Miscellaneous

- A GSI must be a covering index lookup; no such limitation for SQL stores
- CRC32 checksum: `w.Header().Set("x-amz-crc32", fmt.Sprintf("%d", crc32.Checksum(bytes, crc32.IEEETable)))`

Top-level paths will be auto-created:
	`SET a = :n`   --> Create path "a'
But nested paths will _not_ be auto-created:
	`SET a.b = :n` --> An error occurred (ValidationException) when calling the UpdateItem operation: The document path provided in the update expression is invalid for update

Same is true for right operand, but error is different:
	`SET a = !E` --> An error occurred (ValidationException) when calling the UpdateItem operation: The provided expression refers to an attribute that does not exist in the item

In `a.b=c.d`:
- `a` must exist but `a.b` will be auto-created if not exist
- `c.d` must exist; cannot set a null value: "An error occurred (ValidationException) when calling the UpdateItem operation (reached max retries: 0): The provided expression refers to an attribute that does not exist in the item"
