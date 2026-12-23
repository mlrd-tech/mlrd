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
- Metrics disabled by default; set `metrics.endpoint` to enable
- `CreateTable` and `DeleteTable` disabled by default; set `table_admin` in sys config to enable
- `sql.password` must be `${ENV_VAR}` or filename; password literals not allowed by default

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

## TableName Parameter

Whether the request has a top-level `TableName` parameter.

|Op                                 |TableName |Notes |
|-----------------------------------|----------|------|
|BatchExecuteStatement              |          | table in PartiQL statements |
|BatchGetItem                       |          | `RequestItems` keyed by table name |
|BatchWriteItem                     |          | `RequestItems` keyed by table name |
|CreateBackup                       | X        | |
|CreateGlobalTable                  |          | `GlobalTableName` |
|CreateTable                        | X        | |
|DeleteBackup                       |          | `BackupArn` |
|DeleteItem                         | X        | |
|DeleteResourcePolicy               |          | `ResourceArn` |
|DeleteTable                        | X        | |
|DescribeBackup                     |          | `BackupArn` |
|DescribeContinuousBackups          | X        | |
|DescribeContributorInsights        | X        | |
|DescribeEndpoints                  |          | |
|DescribeExport                     |          | `ExportArn` |
|DescribeGlobalTable                |          | `GlobalTableName` |
|DescribeGlobalTableSettings        |          | `GlobalTableName` |
|DescribeImport                     |          | `ImportArn` |
|DescribeKinesisStreamingDestination| X        | |
|DescribeLimits                     |          | |
|DescribeTable                      | X        | |
|DescribeTableReplicaAutoScaling    | X        | |
|DescribeTimeToLive                 | X        | |
|DisableKinesisStreamingDestination | X        | |
|EnableKinesisStreamingDestination  | X        | |
|ExecuteStatement                   |          | table in PartiQL statement |
|ExecuteTransaction                 |          | table in PartiQL statements |
|ExportTableToPointInTime           |          | `TableArn` |
|GetItem                            | X        | |
|GetResourcePolicy                  |          | `ResourceArn` |
|ImportTable                        |          | `TableCreationParameters.TableName` (nested) |
|ListBackups                        | optional | |
|ListContributorInsights            | optional | |
|ListExports                        |          | optional `TableArn` |
|ListGlobalTables                   |          | |
|ListImports                        |          | optional `TableArn` |
|ListTables                         |          | |
|ListTagsOfResource                 |          | `ResourceArn` |
|PutItem                            | X        | |
|PutResourcePolicy                  |          | `ResourceArn` |
|Query                              | X        | |
|RestoreTableFromBackup             |          | `TargetTableName` |
|RestoreTableToPointInTime          |          | `TargetTableName`, optional `SourceTableName` |
|Scan                               | X        | |
|TagResource                        |          | `ResourceArn` |
|TransactGetItems                   |          | table in each `TransactItems` entry |
|TransactWriteItems                 |          | table in each `TransactItems` entry |
|UntagResource                      |          | `ResourceArn` |
|UpdateContinuousBackups            | X        | |
|UpdateContributorInsights          | X        | |
|UpdateGlobalTable                  |          | `GlobalTableName` |
|UpdateGlobalTableSettings          |          | `GlobalTableName` |
|UpdateItem                         | X        | |
|UpdateKinesisStreamingDestination  | X        | |
|UpdateTable                        | X        | |
|UpdateTableReplicaAutoScaling      | X        | |
|UpdateTimeToLive                   | X        | |
