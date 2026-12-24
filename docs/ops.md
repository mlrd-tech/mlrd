# Operating mlrd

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

## Technical Differences

- Error messages (not HTTP status), e.g. an unknown index returns `IndexNotFoundException` instead of `ValidationException`
- Redundant parentheses that DDB rejects are accepted `((a = :v))`, `((a)) = :v`, and `size((l))` returns 400 though DDB accepts it
- Numbers beyond `DECIMAL(65,30)` are silently rounded to 30 decimal places
- `size(size) > :n` (attribute named `size`) returns 400; DDB accepts it
- No local secondary indexes (LSI): CreateTable accepts but ignores them, so a Query on one returns 400 (unknown index)
- Key attributes cannot contain 4-byte characters (e.g. `😀`) because MySQL scheme defintions are stored as utf8mb3 (Basic Multilingual Plane)
- DDB allows `a[ 1 ]` (spaces within brackets), mlrd does not
- DDB does not allow `a[01]` (leading zero), mlrd does

## Modes

For new tables, mlrd operates in one of two modes:

- SQL mode (5): `app -> mlrd:7999 -> SQL`
- DDB mode (0): `app -> mlrd:7999 -> DynamoDB`

In SQL mode (internally: mode 5), mlrd uses only an SQL store; no AWS access needed.
In DDB mode (internally: mode 0), mlrd acts as a proxy between the app and DynamoDB (DDB).
Between these two modes are four migration steps not covered here.

## Table Config

A table config always requires a minimum `ddb` section:

```yaml
ddb:
  table_name: Albums
  primary_key:
    partition_key: "S,Artist"
    sort_key: "S,Title"
```

Add `aws` section (under `ddb`) to specify AWS credentials, else mlrd relies on AWS Go SDK defaults for finding/loading AWS credentials.
If no top-level `sql` section is set, the table runs in DDB mode, else it runs in SQL mode.
mlrd auto-detects SQL type (`mysql` or `postgres`) by port number; set `sql.type` if auto-detect fails.

## Running mlrd

Create MySQL database and user for mlrd:

```sql
CREATE DATABASE mlrd;
CREATE USER IF NOT EXISTS mlrd IDENTIFIED WITH caching_sha2_password BY '...';
GRANT ALL ON mlrd.* TO mlrd@'%';
```

Table config file `albums.yaml`:

```yaml
ddb:
  table_name: Albums
  primary_key:
    partition_key: "S,Artist"
    sort_key: "S,Title"
  indexes:
    Year:
      partition_key: "N,Year"
sql:
  hostname: "db.local:3306"
  username: "mlrd" # default
  password: "${MLRD_PASSWORD}" # env var interpolation
```

Run mlrd:

```sh
mlrd albums.yaml
```

Reconfigure app to connect mlrd using local region and credentials.
For example, in Go with AWS SDK v2:

```go
import (
    "github.com/aws/aws-sdk-go-v2/aws"
    "github.com/aws/aws-sdk-go-v2/credentials"
    "github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

opts := dynamodb.Options{                               
    Region:       "local",
    Credentials:  credentials.NewStaticCredentialsProvider("local", "local", "local"),
    BaseEndpoint: aws.String("http://10.0.0.1:7999"),
}

client := dynamodb.New(opts)
```

## MySQL Privileges

Presume `mlrd` database:

Table admin:

```
CREATE USER IF NOT EXISTS mlrd_admin IDENTIFIED WITH caching_sha2_password BY '...';
GRANT CREATE, DROP, ALTER, INDEX ON mlrd.* TO mlrd_admin@'%';
```

Data user:

```
CREATE USER IF NOT EXISTS mlrd_data IDENTIFIED WITH caching_sha2_password BY '...';
GRANT SELECT, INSERT, UPDATE, DELETE ON mlrd.* TO mlrd_data@'%';
```

## Creating Tables on Other Servers

`table_admin.sql.ddl` creates tables only on the server it connects to, which must be the data table server.
If `heartbeat.sql` or `sharding.lease.sql` is a different server, create those tables manually before starting mlrd: run `mlrd --schemas <table config>` to print the definitions.
The database name must be the same as for the data table.

`DeleteTable` drops only the data table.


