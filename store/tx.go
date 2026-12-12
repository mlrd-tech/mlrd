// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"time"
)

// Tx wraps a sql.Conn on which a transaction is active. LockRow creates a Tx
// to acquire a MEWL in a single round-trip by executing a multi-statement:
// `BEGIN; <MEWL>`. Unlike sql.Tx, this requires special handling of the Conn
// as noted in other comments. Do not reuse a Tx after error, Rollback or
// Commit.
type Tx struct {
	*sql.Conn
	done    bool          // Commit or Rollback called
	timeout time.Duration // Commit and Rollback
}

// TxContextKey is used to pass a Tx in a context.Context.
type TxContextKey struct{}

// BeginTx starts a transaction and executes the multi-statement ms. The caller
// must call Commit or Rollback when done. On error, Tx is nil and ROLLBACK is
// executed automatically (with a 2s timeout).
func BeginTx(ctx context.Context, db *sql.DB, ms string, vals []driver.NamedValue) (*Tx, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	err = conn.Raw(func(conn any) error {
		ex := conn.(driver.ExecerContext)
		_, err := ex.ExecContext(ctx, ms, vals)
		if err != nil {
			if _, rberr := ex.ExecContext(ctx, `ROLLBACK`, nil); rberr != nil {
				// When ROLLBACK fails the conn must be closed because the trx
				// state is unknown. In this case "closed" does _NOT_ mean
				// conn.Close, which is a logical close: put conn back in pool
				// for re-use. Here, "closed" must physically close the network
				// connection and discard the conn so it's not reused. Only way
				// that happens is when database/sql sees driver.ErrBadConn.
				return errors.Join(err, rberr, driver.ErrBadConn)
				// ~~ CRITICAL                 ^^^^^^^^^^^^^^^^^
			}

			// ROLLBACK successful so conn is still valid. conn.Close() below
			// will put it back the pool for reuse.
			return err
		}
		return nil // success
	})
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &Tx{Conn: conn, timeout: 2 * time.Second}, nil
}

// Commit commits the transaction with a separate 2s timeout context.
func (tx *Tx) Commit() error {
	if tx.done {
		return nil
	}
	tx.done = true
	ctx, cancel := context.WithTimeout(context.Background(), tx.timeout)
	defer cancel()
	_, err := tx.ExecContext(ctx, `COMMIT`)
	if err != nil {
		// Same as BeginTx, on error state of transaction is unknown, so the
		// conn must be physically closed and not re-used. sql.Tx does this
		// automatically as needed, but sql.Conn does not and has no public
		// method to discard the conn. But this hack works: sql.Conn.Raw does
		// physically close the conn when it sees ErrBadConn.
		tx.Raw(func(conn any) error { return driver.ErrBadConn })
	}
	tx.Close()
	return err
}

// Rollback rolls back the transaction with a separate 2s timeout context.
func (tx *Tx) Rollback() error {
	if tx.done {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), tx.timeout)
	defer cancel()
	_, err := tx.ExecContext(ctx, `ROLLBACK`)
	if err != nil {
		tx.Raw(func(conn any) error { return driver.ErrBadConn }) // see comments above
	}
	tx.Close()
	return err
}
