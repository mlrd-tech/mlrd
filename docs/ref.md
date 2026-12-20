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

## Design and Intended Use

mlrd is designed for, and defaults to, modern production infrastructure at scale in a trusted environment:

- Four 9s of availability (99.99%)
- 1-to-1 mlrd to app, 1-to-many mlrd to tables
- mlrd: N-many ephemeral pods/containers/instances
- Tables: shared-nothing, long-lived
- Database: managed and sharded
- Human and AI operators
- Trusted, private network
- Metrics and logs shipped off-site

Whereas DynamoDB is a service the app calls, mlrd is a sidecar to (bolted onto) the app.
Alternatively, a fleet of mlrd instances could run separate from the app, effectively bolting onto the SQL database instead.
The app sidecar model is preferred because it doesn't require mlrd fleet management: mlrd scales and rolls with app deployments, whereas the alternative requires explicit monitoring and management of the separate mlrd fleet.

mlrd is _not_ designed, intended, or supported as/with:

- A SaaS or DBaaS
- Temporary or ephemeral tables
- Untrusted or unknown apps/clients
- Access over public internet
- Resale or white labeling
- Gateway, router, or sharding middleware
- A library or package within the app

Regarding the last point: mlrd is designed to be run by another (custom) service container; mlrd/bin/main.go demonstrates how to boot and run the mlrd API.

## Creating Tables on Other Servers

`table_admin.sql.ddl` creates tables only on the server it connects to, which must be the data table server.
If `heartbeat.sql` or `sharding.lease.sql` is a different server, create those tables manually before starting mlrd: run `mlrd --schemas <table config>` to print the definitions.
The database name must be the same as for the data table.

`DeleteTable` drops only the data table.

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
