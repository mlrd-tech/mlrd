// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package db_test

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-test/deep"
	"github.com/mlrd-tech/mlrd/db"
	"github.com/mlrd-tech/mlrd/ddb"
	"github.com/mlrd-tech/mlrd/ff"
	"github.com/mlrd-tech/mlrd/test"
	"github.com/mlrd-tech/mlrd/util"
	"gopkg.in/yaml.v3"
)

func Test_Table(t *testing.T) {
	ddbTable := ddb.Table{
		TableName: "Albums",
		PrimaryKey: &ddb.Index{
			PartitionKey: "S,Artist",
		},
	}
	test.Nil(t, ddbTable.Finalize(ff.Set{}))

	sql := db.Node{
		Db:        "db1",
		TableName: "Albums",
	}
	pk := db.KeyColumn{Name: "pk", Code: ddb.S}

	got := db.NewTable(ddbTable, sql)
	expect := db.Table{
		DDB:     `Albums`,
		Name:    "`db1`.`Albums`",
		PriCols: "pk, NULL",
		Pk:      pk,
	}
	if diff := deep.Equal(got, expect); diff != nil {
		t.Error(diff)
	}

	d := got.Database()
	if d != "`db1`" {
		t.Errorf("got db %s, expected `db1`", d)
	}

	got = db.NewInternalTable("hb", got)
	expect = db.Table{
		DDB:     `Albums`,
		Name:    "`db1`.`_$hb_Albums`",
		PriCols: "pk, NULL",
		Pk:      pk,
	}
	if diff := deep.Equal(got, expect); diff != nil {
		t.Error(diff)
	}
}

func Test_Password_Marshalling(t *testing.T) {
	// Passwords are util.HiddenString not string so they won't print or
	// marshal. To manually confirm this, set Username: passwd and the test
	// will fail.
	passwd := "heck_no"
	cfg := db.Node{
		Username: "mlrd",
		Password: util.HiddenString(passwd),
	}
	bytes, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}

	f, err := os.CreateTemp("", "example")
	if err != nil {
		log.Fatal(err)
	}
	f.Close()
	defer os.Remove(f.Name())
	err = os.WriteFile(f.Name(), bytes, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	bytes, err = os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bytes), passwd) {
		t.Errorf("yaml marshalled db.Node contains password '%s':\n%s\n", passwd, string(bytes))
	}
}

func Test_AutoCredentials_PasswordFilePerms(t *testing.T) { // @AI [dn]
	file := filepath.Join(t.TempDir(), "passwd")
	if err := os.WriteFile(file, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := db.AutoCredentials(db.Node{Username: "mlrd", Password: util.HiddenString(file)})
	if err != nil {
		t.Fatal(err)
	}
	for perm, ok := range map[os.FileMode]bool{
		0o600: true,
		0o400: true,
		0o700: false,
		0o640: false,
		0o604: false,
		0o644: false,
	} {
		if err := os.Chmod(file, perm); err != nil {
			t.Fatal(err)
		}
		creds, err := f(context.Background())
		if (err == nil) != ok {
			t.Errorf("%04o: got err %v, expected ok=%t", perm, err, ok)
		}
		if ok && string(creds.Password) != "secret" {
			t.Errorf("%04o: got password %q, expected %q", perm, string(creds.Password), "secret")
		}
	}
}

func Test_AutoCredentials_EnvVar(t *testing.T) { // @AI [dn]
	t.Setenv("MLRD_TEST_PASSWORD", "secret")
	f, err := db.AutoCredentials(db.Node{Username: "mlrd", Password: "${MLRD_TEST_PASSWORD}"})
	if err != nil {
		t.Fatal(err)
	}
	creds, err := f(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if string(creds.Password) != "secret" {
		t.Errorf("got password %q, expected %q", string(creds.Password), "secret")
	}
}

func Test_AutoCredentials_PasswordFileNewline(t *testing.T) { // @AI [dn]
	file := filepath.Join(t.TempDir(), "passwd")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := db.AutoCredentials(db.Node{Username: "mlrd", Password: util.HiddenString(file)})
	if err != nil {
		t.Fatal(err)
	}
	for _, contents := range []string{"secret", "secret\n", "secret\r\n", "secret\n\n"} {
		if err := os.WriteFile(file, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		creds, err := f(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if string(creds.Password) != "secret" {
			t.Errorf("file %q: got password %q, expected %q", contents, string(creds.Password), "secret")
		}
	}
}
