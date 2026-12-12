# Operating mlrd

For new tables, mlrd operates in one of two modes:

- SQL mode (5): `app -> mlrd:7999 -> SQL`
- DDB mode (0): `app -> mlrd:7999 -> DynamoDB`

In SQL mode (internally: mode 5), mlrd uses only an SQL store; no AWS access needed.
In DDB mode (internally: mode 0), mlrd acts as a proxy between the app and DynamoDB (DDB).
Between these two modes are four migration steps not covered here.

A table config always requires a `ddb` section:

```yaml
ddb:
  table_name: Albums
```

If no `sql` section is set, the table runs in DDB mode, else it runs in SQL mode.

## Quick Reference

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
