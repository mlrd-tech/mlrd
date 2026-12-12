# mlrd ~ DynamoDB-compatible API on SQL

mlrd (pronounced "mallard", as in the 🦆) is a massively-scalable DynamoDB-compatible API backed by MySQL 8.4+ and (later) PostgreSQL.

In 2025 DynamoDB on SQL was a novel idea, but as of 2026 mlrd joins a list of drop-in replacements for DynamoDB:

* [AWS ExtendDB](https://extenddb.org/)
* [Alibaba PolarDB-DDB](https://www.alibabacloud.com/en/product/polardb-ddb)
* [LocalStack DynamoDB](https://docs.localstack.cloud/aws/services/dynamodb/)

Not to mention what's probably the first DynamoDB alternative: [ScyllaDB Alternator](https://www.scylladb.com/technologies/dynamodb-api/).

## Docs &amp; Usage

Ask AI.
It groks every aspect and detail of mlrd with ease.

At present, the entire codebase--including tests--is only 103,814 words.
Your AI context window is probably double that.
What more is there to document than literally every bit of code?

[docs/](docs/) are mostly notes and references for humans, though it might help AI too.

## Why mlrd?

| Alternative  | Free Open Source | Backed by SQL | Massive Scale | Safe Migration |
|--------------|------------------|---------------|---------------|----------------|
| mlrd         | ✅ | ✅ | ✅ | ✅ |
| ExtendDB     | ✅ | ✅ |    |    |
| PolarDB-DDB  |    | ✅ | ✅ | ?  |
| LocalStack   | ✅ | ✅ |    |    |
| ScyllaDB Alt.| ✅ |    | ✅ | ✅ |

mlrd was purpose-built from the ground up for **massive scale with horizontal scale-out and sharding**.
Deploy 50 mlrd in Kubernetes to access 200 database shards managed by [PlanetScale](https://planetscale.com/) or [Supabase](https://supabase.com/)&mdash;or more.
That's the way to achieve massive scale.

And mlrd can also run as a single instance on a single database, which is probably &gt; 80% of use cases.

## Safe Migration

mlrd was also purpose-built from the ground up to solve a much more difficult problem than emulating DynamoDB: _safely_ migrating from DynamoDB to SQL.

A safe database migration usually requires dual writes (writing to both data stores), shadow reads, "escape hatches", and other safeguards.
With DynamoDB this is virtually impossible, but mlrd solves it.
Get in touch if you need to migrate.

## Status

**NOT PRODUCTION-READY**

mlrd is brand-new, very well tested, and written by a [human database expert](https://l8.engineer/).
It works quite well but it's not recommended for production at this time.

Contact [mlrd.tech](https://mlrd.tech/) if you want to run it in production or need help migrating.

## Copyright

mlrd is an original work written by a human and, as such, is protected by copyright laws.
See the [LICENSE](LICENSE) file.

Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
