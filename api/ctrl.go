// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"gopkg.in/yaml.v3"

	"github.com/mlrd-tech/mlrd"
	"github.com/mlrd-tech/mlrd/bg"
	"github.com/mlrd-tech/mlrd/config"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	merr "github.com/mlrd-tech/mlrd/errors"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/heartbeat"
	"github.com/mlrd-tech/mlrd/metrics"
	"github.com/mlrd-tech/mlrd/migration"
	"github.com/mlrd-tech/mlrd/mlog"
	"github.com/mlrd-tech/mlrd/mysql"
	"github.com/mlrd-tech/mlrd/shard"
	"github.com/mlrd-tech/mlrd/ttl"
)

func (a *API) initTable(ctx context.Context, tc *config.Table) error {
	// ~~
	// ~~ Caller must hold a.ctrlLock!
	// ~~ DO NOT return early! New table added to a.tables only at the end.
	// ~~

	tableName := tc.DDB.TableName
	mlog.Debug(mlog.INIT, tableName, "api.initTable")
	tbl := newTable(tc)

	// Shutdown funcs are saved with the table at the end (see API.Stop);
	// but if initTable fails, stop anything that was started
	var shutdown []func(context.Context) error
	ok := false
	defer func() {
		if !ok {
			// initTable ctx might have timed out, so use a new one to give
			// background tasks a moment to shut down
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			for _, f := range shutdown {
				if err := f(ctx); err != nil {
					mlog.Warn(mlog.API, tableName, "shutdown: %s", err)
				}
			}
		}
	}()

	// Metrics --------------------------------------------------------------

	// Always create table metrics (tm) even if disabled so we don't have to
	// check "if tm != nil { tm.Inc() }" everywhere. If disabled, certain
	// funcs are no-op, but the real effect is not starting a Reporter.
	tbl.tm = metrics.NewRecorder(
		false,                 // table metrics, not sys metrics
		!tc.Metrics.Enabled(), // disabled?
		tc.Metrics,            // table metrics config
		tableName,
	)
	if tc.Metrics.Enabled() {
		r := metrics.Reporter{
			R:         tbl.tm,
			Freq:      tc.Metrics.D,
			TableName: tableName,
		}
		if err := r.Start(mlrd.Ctx); err != nil {
			return fmt.Errorf("start metrics: %s", err)
		}
		shutdown = append(shutdown, r.Stop)
	} else {
		mlog.Info(mlog.INIT, tableName, "metrics disabled")
	}

	// DDB ------------------------------------------------------------------

	// Need DDB client in every mode except SQL-only modes 4 and 5
	if tc.Mode < config.MODE_4_SQL {
		tbl.ddbClient = ddb.NewClient(tc.DDB, tbl.tm)
		if err := tbl.ddbClient.Init(ctx, tc.DDB.AWS, tc.Flags.Enabled(ff.DDB_AUTO_TABLE)); err != nil {
			return fmt.Errorf("ddb.Client.Init: %w", err)
		}
	}

	// SQL ------------------------------------------------------------------

	var td db.Table
	var ctrl db.DDL
	var jr *bg.JobRunner
	if tc.Mode != config.MODE_0_DDB {
		td = db.NewTable(*tc.DDB, tc.SQL.Node)

		// Init SQL data store and check (but don't alter) table unless SQL
		// table admin already did it above (i.e. avoid double check)
		tbl.sqlStore = mysql.NewStore(tc.SQL, tc.DDB, tc.Limit, tbl.tm)
		if err := tbl.sqlStore.Init(ctx, a.sqlDDL); err != nil {
			return fmt.Errorf("mysql.Store.Init: %w", err)
		}

		// -- TTL -----------------------------------------------------------
		if tc.DDB.TTL != "" {
			// TTL needs the sharding subsystem, even when it's a mono shard,
			// to ensure the deployed mlrd don't all hammer the db at the same
			// time with TTL deletes

			var shards db.ShardInventory
			if tc.Sharding.Method == `mono` {
				// Mono shard = table not sharded (default). But MonoShard
				// implements sharding interfaces so all code can presume
				// sharding and work as-is sharded or not (mono) sharded.
				mono, err := shard.NewMonoShard(ctx, tableName, tc.Sharding)
				if err != nil {
					return err
				}
				shards = mono
			} else {
				switch tc.Sharding.Method {
				case `vitess`: // @todo
				default:
					return fmt.Errorf("unsupported sharding.method: %s", tc.Sharding.Method)
				}
			}

			sls := mysql.NewShardLease(td, tc.Sharding.Lease.SQL)
			if err := sls.Init(ctx, a.sqlDDL); err != nil {
				return err
			}

			shardLeaser, err := shard.NewLeaser(ctx, shards, sls, td, tc.Sharding)
			if err != nil {
				return err
			}
			shutdown = append(shutdown, shardLeaser.Stop)

			spec := ttl.Spec{Attribute: tc.DDB.TTL}
			if err := spec.Finalize(); err != nil {
				return err
			}

			jr = bg.NewJobRunner()
			j := ttl.NewTTL(td, tbl.readOnly, spec, shardLeaser, tc.DDB.PrimaryKey, a.InternalWrite)
			if _, err := jr.Save(j); err != nil {
				return err
			}
			if err := jr.Run(j); err != nil {
				return err
			}
			shutdown = append(shutdown, jr.Shutdown)
		}
	}

	// -- Heartbeat and/or Migration ----------------------------------------

	var hb heartbeat.Keeper
	var stateFunc func() heartbeat.State
	var onlineFunc func(bool)
	if tc.Heartbeat != nil {
		s := mysql.NewHeartbeat(td, *tc.Heartbeat.SQL) // @todo td empty here in mode 0
		if err := s.Init(ctx, tc.Mode, a.sqlDDL); err != nil {
			return err
		}

		hb = heartbeat.NewKeeper(tableName, *tc.Heartbeat, s)
	}

	writable := false // start read-only by default
	if tc.Migration != nil {
		if migration.NewGuide == nil {
			return migration.ErrNotSupported
		}
		tbl.mg = migration.NewGuide.Make(migration.Args{
			TableName:       tableName,
			TableMetrics:    tbl.tm,
			TableReadOnly:   tbl.readOnly,
			MigrationConfig: tc.Migration,
			DDBTable:        tc.DDB,
			DDBClient:       tbl.ddbClient,
			SQLStore:        tbl.sqlStore,
			FleetReady:      hb.AllReady,
		})
		stateFunc = func() heartbeat.State {
			run, wait := tbl.mg.Steps()
			return heartbeat.State{
				ConfigStep:  tc.Mode,
				RunningStep: run,
				WaitingStep: wait,
				ReadOnly:    tbl.readOnly.Load(),
			}
		}
		onlineFunc = tbl.mg.Online
	} else {
		// In DDB or SQL mode, start read-only as configured (default: false)
		writable = !tc.ReadOnly

		stateFunc = func() heartbeat.State {
			return heartbeat.State{
				ConfigStep:  tc.Mode,
				RunningStep: tc.Mode,
				ReadOnly:    tbl.readOnly.Load(),
			}
		}
		onlineFunc = func(bool) {}
	}

	// Start heartbeat first
	if hb != nil {
		if err := hb.Init(ctx, stateFunc, onlineFunc); err != nil {
			return fmt.Errorf("heatbeat.Keeper.Init: %w", err)
		}
		hb.Start()
		shutdown = append(shutdown, hb.Stop)
	}

	// Then start migration guide
	if tbl.mg != nil {
		mlog.Debug(mlog.TABLE, tableName, "init migration")
		var err error
		writable, err = tbl.mg.Init(ctx)
		if err != nil {
			return fmt.Errorf("migration.Guide.Init: %w", err)
		}
		shutdown = append(shutdown, tbl.mg.Stop)
	}

	// -- Make table writable? ----------------------------------------------

	tbl.readOnly.Store(!writable)
	if !writable {
		mlog.Warn(mlog.INIT, tableName, "read-only ON")
	}

	// -- Save/enable table -------------------------------------------------
	a.Lock()
	ti := tableInfo{
		tc:       tc,
		tbl:      tbl,
		bg:       jr,
		reqNo:    new(atomic.Uint64),
		ctrl:     ctrl,
		shutdown: shutdown,
	}
	a.tables[tableName] = ti
	a.Unlock()
	ok = true
	return nil
}

func (a *API) PrintTables() {
	tableNames := slices.Collect(maps.Keys(a.tables))
	sort.Strings(tableNames)
	for i, tableName := range tableNames {
		ti := a.tables[tableName]
		if ti.tc.Mode == config.MODE_0_DDB {
			continue
		}
		td := db.NewTable(*ti.tc.DDB, ti.tc.SQL.Node)

		// Data store
		s := mysql.NewStore(ti.tc.SQL, ti.tc.DDB, ti.tc.Limit, nil)
		_, def := s.Table()
		fmt.Println(def)

		// Heartbeat store (usually for migration)
		if ti.tc.Heartbeat != nil {
			s := mysql.NewHeartbeat(td, *ti.tc.Heartbeat.SQL) // @todo td empty here in mode 0
			_, def := s.Table()
			fmt.Printf("\n%s\n", def)
		}

		// Shard store (for TTL deletes)
		if ti.tc.DDB.TTL != "" {
			s := mysql.NewShardLease(td, ti.tc.Sharding.Lease.SQL)
			_, def := s.Table()
			fmt.Printf("\n%s\n", def)
		}

		// Two blank lines separate tables
		if i < len(tableNames)-1 {
			fmt.Printf("\n\n")
		}
	}
}

type anyInput map[string]any

func (i anyInput) String(n string) string {
	v, ok := i[n]
	if !ok {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

func (i anyInput) Number(n string) int64 {
	v, ok := i[n]
	if !ok {
		return 0
	}
	f, ok := v.(float64)
	if !ok {
		return 0
	}
	return int64(f)
}

func (a *API) listTables(rc requestContext) {
	// ExclusiveStartTableName string
	// Limit                   int
	var input anyInput
	if err := json.Unmarshal(rc.b, &input); err != nil {
		a.replyError(rc, merr.ErrDecodeInput{As: "ListTables", Err: err})
		return
	}
	start := input.String("ExclusiveStartTableName")
	limit := int(input.Number("Limit"))
	if limit < 1 || limit > 100 {
		limit = 100 // DDB default and max
	}

	// [a , b , c ]
	//  0   1   2    3
	a.RLock()
	tableNames := slices.Sorted(maps.Keys(a.tables))
	a.RUnlock()
	first := 0
	if start != "" {
		first = -1
		for i, name := range tableNames {
			if name != start {
				continue
			}
			first = i + 1
			break
		}
		if first == -1 {
			out := &dynamodb.ListTablesOutput{TableNames: []string{}}
			a.reply(rc, out) // it's what DDB does
			return
		}
	}

	last := len(tableNames)
	if limit == 0 {
		limit = 100
	}
	last = first + limit
	last = min(last, len(tableNames))

	out := &dynamodb.ListTablesOutput{
		TableNames: tableNames[first:last],
	}
	if last < len(tableNames) {
		lastEval := tableNames[last-1]
		out.LastEvaluatedTableName = aws.String(lastEval)
	}

	a.reply(rc, out)
}

func (a *API) describeTable(rc requestContext) {
	var input anyInput
	if err := json.Unmarshal(rc.b, &input); err != nil {
		a.replyError(rc, merr.ErrDecodeInput{As: "DescribeTable", Err: err})
		return
	}
	tableName := input.String("TableName")
	a.RLock()
	ti, ok := a.tables[tableName]
	a.RUnlock()
	if !ok {
		a.replyError(rc, merr.BadRequest(merr.B_UNKNOWN_TABLE, "", tableName))
		return
	}
	tc := ti.tc

	if tc.Mode == config.MODE_0_DDB {
		out, err := ti.tbl.ddbClient.DDB().DescribeTable(rc.ctx, &dynamodb.DescribeTableInput{TableName: aws.String(tableName)})
		if err != nil {
			a.replyError(rc, merr.ErrDDB{Err: err})
			return
		}
		a.reply(rc, out)
		return
	}

	info := ddb.TableInfo{
		TableName:  tc.DDB.TableName,
		PrimaryKey: tc.DDB.PrimaryKey,
		Indexes:    tc.DDB.Indexes,
	}
	a.reply(rc, info)
}

func (a *API) createTable(rc requestContext) {
	tblAdmin := a.sys.TableAdmin
	if tblAdmin == nil {
		a.replyError(rc, merr.BadRequest(merr.B_INVALID, "", "CreateTable disabled (sys.table_admin not configured)"))
		return
	}

	// Acquire ctrl lock then check context to make sure the request didn't
	// timeout while waiting for the lock
	a.ctrlLock.Lock()
	defer a.ctrlLock.Unlock()
	if err := rc.ctx.Err(); err != nil {
		a.replyError(rc, merr.Internal(fmt.Errorf("ctrl lock timeout"), mlog.API, ""))
		return
	}

	input := new(dynamodb.CreateTableInput)
	if err := json.Unmarshal(rc.b, input); err != nil {
		a.replyError(rc, merr.ErrDecodeInput{As: "CreateTableInput", Err: err})
		return
	}

	if input.TableName == nil || *input.TableName == "" {
		err := merr.ErrBadRequest{
			Msg:    "TableName required",
			Subsys: mlog.API,
		}
		a.replyError(rc, err)
		return
	}

	tableName := *input.TableName
	if !ddb.ValidTableName(tableName) {
		err := merr.ErrBadRequest{
			Msg:    "invalid table name",
			Subsys: mlog.API,
		}
		a.replyError(rc, err)
		return
	}

	a.RLock()
	_, ok := a.tables[tableName]
	a.RUnlock()
	if ok {
		err := merr.ErrBadRequest{
			Msg:       "table " + tableName + " already exists",
			Subsys:    mlog.API,
			Exception: "ResourceInUseException",
		}
		a.replyError(rc, err)
		return
	}

	// ----------------------------------------------------------------------
	// Build table.Config from DDB input

	attribs := map[string]string{}
	for _, attrib := range input.AttributeDefinitions {
		if attrib.AttributeName == nil {
			err := merr.ErrBadRequest{
				Msg:    "empty attribute name",
				Subsys: mlog.API,
			}
			a.replyError(rc, err)
			return
		}
		switch string(attrib.AttributeType) {
		case "N", "S", "B":
		default:
			err := merr.ErrBadRequest{
				Msg:       "invalid attribute type: " + string(attrib.AttributeType),
				Subsys:    mlog.API,
				TableName: tableName,
			}
			a.replyError(rc, err)
			return
		}
		attribs[*attrib.AttributeName] = string(attrib.AttributeType)
	}

	pk := &ddb.Index{}
	if err := parseKey(input.KeySchema, attribs, "", pk, nil, nil); err != nil {
		a.replyError(rc, err)
		return
	}

	indexes := map[string]*ddb.Index{}
	for _, gsi := range input.GlobalSecondaryIndexes {
		if gsi.IndexName == nil || *gsi.IndexName == "" {
			err := merr.ErrBadRequest{
				Msg:       "empty global secondary index name",
				Subsys:    mlog.API,
				TableName: tableName,
			}
			a.replyError(rc, err)
			return
		}
		if gsi.Projection == nil {
			err := merr.ErrBadRequest{
				Msg:       "missing global secondary index projection",
				Subsys:    mlog.API,
				TableName: tableName,
			}
			a.replyError(rc, err)
			return

		}
		idx := &ddb.Index{}
		if err := parseKey(gsi.KeySchema, attribs, *gsi.IndexName, idx, gsi.Projection, pk); err != nil {
			a.replyError(rc, err)
			return
		}
		indexes[*gsi.IndexName] = idx
	}

	tc := &config.Table{
		DDB: &ddb.Table{
			TableName:  tableName,
			PrimaryKey: pk,
			Indexes:    indexes,
		},
		Mode: config.MODE_5_SQL, // default
	}

	for _, tag := range input.Tags {
		if tag.Key == nil || tag.Value == nil {
			continue
		}
		switch *tag.Key {
		case "mode":
			switch *tag.Value {
			case config.ModeName[config.MODE_0_DDB]:
				tc.Mode = config.MODE_0_DDB
			case config.ModeName[config.MODE_5_SQL]:
				tc.Mode = config.MODE_5_SQL
			default:
				a.replyError(rc, merr.BadRequest(merr.B_INVALID, tableName, fmt.Sprintf("invalid mode name: %s", *tag.Value)))
				return
			}
		case "migration":
			if migration.NewGuide != nil {
				var m migration.Config
				if err := json.Unmarshal([]byte(*tag.Value), &m); err != nil {
					errMsg := fmt.Sprintf("error decoding migration config: %s", err)
					a.replyError(rc, merr.BadRequest(merr.B_INVALID, tableName, errMsg))
					return
				}
				tc.Migration = &m
				mlog.Debug(mlog.TABLE, tableName, "createTable: migration: %+v", tc.Migration)
			}
		case "disable":
			flags := strings.Split(*tag.Value, ",")
			tc.Flags = ff.Set(flags)
		default:
			mlog.Warn(mlog.TABLE, tableName, "unknown tag, ignoring: %+v", tag)
		}
	}

	// Make sure the table can be created in the requested mode. Without this,
	// tc.Finalize changes sql mode to ddb mode if tc.SQL isn't set.
	if tc.Mode == config.MODE_0_DDB && a.ddbDDL == nil {
		a.replyError(rc, merr.BadRequest(merr.B_INVALID, tableName, fmt.Sprintf("cannot create %s in DynamoDB because sys.table_admin.aws.ddl not set", tableName)))
		return
	}
	if tc.Mode != config.MODE_0_DDB && a.sqlDDL == nil {
		a.replyError(rc, merr.BadRequest(merr.B_INVALID, tableName, fmt.Sprintf("cannot create %s in SQL because sys.table_admin.sql.ddl not set", tableName)))
		return
	}

	if tc.Mode > config.MODE_0_DDB {
		// Drop privileges: SQL admin -> data user
		dataUser := tblAdmin.SQL.Data  // shallow copy ok
		dataUser.TableName = tableName // ~~ MUST CHANGE ~~
		tc.SQL = &db.Config{Node: dataUser}
	}

	if err := tc.Finalize(a.sys); err != nil {
		a.replyError(rc, merr.BadRequest(
			merr.B_INVALID,
			tableName,
			fmt.Sprintf("invalid table config: %s", err)))
		return
	}

	// -- Init table --------------------------------------------------------

	if a.ddbDDL != nil && tc.Mode < config.MODE_4_SQL {
		_, err := a.ddbDDL.CreateTable(rc.ctx, input)
		if err != nil {
			a.replyError(rc, merr.ErrDDB{Err: err})
			return
		}
	}

	if err := a.initTable(rc.ctx, tc); err != nil {
		a.replyError(rc, merr.Internal(err, mlog.INIT, tableName))
		return
	}
	mlog.Info(mlog.INIT, tableName, "new table %s online, mode %s", tableName, config.ModeName[tc.Mode])

	// -- Save table config to disk -----------------------------------------

	if a.sys.TableAdmin.ConfigDir != "" {
		bytes, err := yaml.Marshal(tc)
		if err != nil {
			a.replyError(rc, merr.Internal(err, mlog.API, tableName))
			return
		}
		configFile := filepath.Join(a.sys.TableAdmin.ConfigDir, *input.TableName+".yaml")
		if err := os.WriteFile(configFile, bytes, 0o600); err != nil {
			werr := fmt.Errorf("cannot write %s: %s", configFile, err)
			a.replyError(rc, merr.Internal(werr, mlog.API, tableName))
			return
		}
	}

	// Done, reply to client
	out2 := CreateTableOutput{
		CreateTableOutput: &dynamodb.CreateTableOutput{
			TableDescription: &types.TableDescription{
				TableName:                 input.TableName,
				DeletionProtectionEnabled: aws.Bool(false),
				TableStatus:               types.TableStatusActive,
			},
		},
		CreationDateTime: time.Now().Unix(),
	}
	a.reply(rc, out2)
}

type CreateTableOutput struct {
	*dynamodb.CreateTableOutput
	CreationDateTime int64
}

func parseKey(schema []types.KeySchemaElement, attribs map[string]string, name string, idx *ddb.Index, proj *types.Projection, pri *ddb.Index) merr.Error {
	for _, k := range schema {
		if k.AttributeName == nil {
			return merr.ErrBadRequest{
				Msg:    "empty key schema attribute name",
				Subsys: mlog.API,
			}
		}
		at, ok := attribs[*k.AttributeName]
		if !ok {
			return merr.ErrBadRequest{
				Msg:    "attribute type not defined for " + *k.AttributeName,
				Subsys: mlog.API,
			}
		}
		switch k.KeyType {
		case "HASH":
			idx.PartitionKey = at + "," + *k.AttributeName
		case "RANGE":
			idx.SortKey = at + "," + *k.AttributeName
		default:
			return merr.ErrBadRequest{
				Msg:    "invalid key type for " + *k.AttributeName,
				Subsys: mlog.API,
			}
		}
	}

	if proj != nil {
		idx.Project = strings.ToUpper(string(proj.ProjectionType))
		if len(proj.NonKeyAttributes) > 0 {
			idx.Include = make([]string, len(proj.NonKeyAttributes))
			copy(idx.Include, proj.NonKeyAttributes)
		}
	}

	if err := idx.Parse(name, pri); err != nil {
		return merr.ErrBadRequest{
			Msg:    fmt.Sprintf("%s: invalid index: %s", name, err),
			Subsys: mlog.API,
		}
	}

	return nil
}

func (a *API) deleteTable(rc requestContext) {
	tblAdmin := a.sys.TableAdmin
	if tblAdmin == nil {
		a.replyError(rc, merr.BadRequest(merr.B_INVALID, "", "DeleteTable disabled (sys.table_admin not configured)"))
		return
	}

	a.ctrlLock.Lock()
	defer a.ctrlLock.Unlock()
	if err := rc.ctx.Err(); err != nil {
		a.replyError(rc, merr.Internal(fmt.Errorf("ctrl lock timeout"), mlog.API, ""))
		return
	}

	input := new(dynamodb.DeleteTableInput)
	if err := json.Unmarshal(rc.b, input); err != nil {
		a.replyError(rc, merr.ErrDecodeInput{As: "DeleteTableInput", Err: err})
		return
	}

	if input.TableName == nil || *input.TableName == "" {
		err := merr.ErrBadRequest{
			Msg:    "TableName required",
			Subsys: mlog.API,
		}
		a.replyError(rc, err)
		return
	}

	tableName := *input.TableName
	if !ddb.ValidTableName(tableName) {
		err := merr.ErrBadRequest{
			Msg:    "invalid table name",
			Subsys: mlog.API,
		}
		a.replyError(rc, err)
		return
	}

	a.RLock()
	ti, ok := a.tables[tableName]
	a.RUnlock()
	if !ok {
		a.replyError(rc, merr.BadRequest(merr.B_UNKNOWN_TABLE, "", tableName))
		return
	}

	// Before shutdown, make sure the delete can work
	if ti.tc.Mode < config.MODE_4_SQL && a.ddbDDL == nil {
		a.replyError(rc, merr.BadRequest(merr.B_INVALID, "", fmt.Sprintf("cannot delete %s from DynamoDB because sys.table_admin.aws.ddl not set", tableName)))
		return
	}
	if ti.tc.Mode != config.MODE_0_DDB && a.sqlDDL == nil {
		a.replyError(rc, merr.BadRequest(merr.B_INVALID, "", fmt.Sprintf("cannot delete %s from SQL because sys.table_admin.sql.ddl not set", tableName)))
		return
	}

	// Stop background jobs that might be accessing table. Do before deleting
	// table from a.tables or getting exclusive a.Lock because bg job might be
	// executing writes that acquire a read lock. So if this holds and X lock
	// then an async bg job tries to get an R lock, that's a deadlock.
	for _, f := range ti.shutdown {
		if err := f(rc.ctx); err != nil {
			mlog.Warn(mlog.API, tableName, "shutdown: %s", err)
		}
	}

	// Remove table. Since all handlers call getTable first, this will cause
	// all access to return "table not found".
	ti.tbl.readOnly.Store(true)
	a.Lock()
	delete(a.tables, tableName)
	a.Unlock()

	// Delete table from DDB
	if ti.tc.Mode < config.MODE_4_SQL {
		_, err := a.ddbDDL.DeleteTable(rc.ctx, input)
		if err != nil {
			a.replyError(rc, merr.ErrDDB{Err: err})
			return
		}
	}

	// Delete table from SQL store
	if ti.tc.Mode != config.MODE_0_DDB {
		td := db.NewTable(*ti.tc.DDB, ti.tc.SQL.Node)
		if err := a.sqlDDL.DropTable(rc.ctx, td); err != nil {
			werr := merr.ErrInternal{
				Msg:    fmt.Sprintf("DropTable: %s: %s", td, err),
				Subsys: mlog.API,
			}
			a.replyError(rc, werr)
			return
		}
	}

	// Final reply: the now-deleted table description
	type r struct {
		TableDescription *types.TableDescription
	}
	resp := r{
		TableDescription: &types.TableDescription{
			TableName:   input.TableName,
			TableStatus: types.TableStatusDeleting,
		},
	}
	a.reply(rc, resp)
}
