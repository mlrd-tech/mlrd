// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0
// Made in Canada by a human

// Package mlrd provides the running instance ID and context. Cancelling the
// mlrd context cleanly terminates the process, which happens on signal.
package mlrd

import (
	"context"
	"math/rand"
	"strconv"
)

const VERSION = "0.0.0"

var (
	Id   string
	Ctx  context.Context
	Stop context.CancelFunc
)

func init() {
	Id = "mlrd-" + strconv.Itoa(rand.Int())
	Ctx, Stop = context.WithCancel(context.Background())
}
