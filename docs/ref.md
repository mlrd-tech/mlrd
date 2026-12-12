## mlrd Quick Reference

- mlrd port :7999
- Command line: `mlrd [flags] [table_config_file...]`
- SQL supported: MySQL 8.4+ (Postgres planned)
- Modes:
  - 0: ddb
  - 1: backfill # migration step
  - 2: sync     # migration step
  - 3: pre-sql  # migration step
  - 4: sql      # migration step
  - 5: sql
- mlrd uses exclusive port binding instead of a PID file
- To stop mlrd: interrupt or SIGTERM signal

## Expressions

|Op                |Cond |Filter |Key |Project |Update |
|------------------|-----|-------|----|--------|-------|
|GetItem           |     |       |    | X      |       |
|BatchGetItem      |     |       |    | X      |       |
|Query             |     | X     | X  | X      |       |
|Scan              |     | X     |    | X      |       |
|TransactGetItems  |     |       |    | X      |       |
|~~~~~~~~~~~~~~~~~~|~~~~~|~~~~~~~|~~~~|~~~~~~~~|~~~~~~~|
|PutIem            | X   |       |    |        |       |
|UpdateItem        | X   |       |    |        | X     |
|DeleteItem        | X   |       |    |        |       |
|BatchWriteItem    |     |       |    |        |       |
|TransactWriteItems|     |       |    |        |       |

## Legacy Expressions

| Legacy Parameter      | Current Parameter  |
|-----------------------|--------------------|
| `AttributesToGet`     | `ProjectionExpression` |
| `AttributeUpdates`    | `UpdateExpression` |
| `ConditionalOperator` | `ConditionExpression` (Query) or `FilterExpression` (Scan) |
| `Expected`            | `ConditionExpression` |
| `KeyConditions`       | `KeyConditionExpression` |
| `QueryFilter`         | `FilterExpression` |
| `ScanFilter`          | `FilterExpression` |

## Return Values

|Op                |NONE |`ALL_OLD`|`ALL_NEW`|`UPDATE_OLD`|`UPDATE_NEW`|
|------------------|-----|---------|---------|------------|------------|
|PutItem           | X   | X       |         |            |            |
|UpdateItem        | X   | X       | X       | X          | X          |
|DeleteItem        | X   | X       |         |            |            |
|BatchWriteItem    |     |         |         |            |            |
|TransactWriteItems|     |         |         |            |            |

