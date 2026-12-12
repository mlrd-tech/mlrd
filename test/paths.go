// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package test

var PathNameEscape = [][]string{
	{`a'b`, `$."a''b"`},
	{`a"b`, `$."a\\"b"`},
	{`a\b`, `$."a\\\\b"`},
	{`a.b`, `$."a.b"`},
	{`a b`, `$."a b"`},
	{`x'); DROP TABLE t; -- `, `$."x''); DROP TABLE t; -- "`},
	{`né`, `$."né"`},
	{`😑`, `$."😑"`},
	{`a..b`, `$."a..b"`},
}
