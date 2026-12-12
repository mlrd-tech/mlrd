// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"fmt"
	"time"

	"github.com/mlrd-tech/mlrd/util"
)

type Config struct {
	Endpoint    string
	Freq        string
	Percentiles []float64
	Sampling    Sample
	// --
	D       time.Duration `yaml:"-" json:"-"`
	Disable bool
	final   bool
}

/*
Sample rate:

	N    = %
	---- ---
	1    100
	2    50
	3    33
	4    25
	5    20
	10   10
	20   5
	50   2
	100  1
	1000 0.1
*/
type Sample struct {
	ResponseTime uint64 `yaml:"response_time"`
}

const OTEL_GRPC_PORT = "4317"

func Default() Config {
	return Config{
		Endpoint:    "", // disabled
		Freq:        "5s",
		Percentiles: []float64{50, 99},
		Sampling: Sample{
			ResponseTime: 4, // 25%
		},
	}
}

func (c *Config) Finalize() error {
	// Table.Metrics can point to SysConfig.Metrics that's already finalized.
	// This only happens if Table.Metrics isn't explicitly set, so no need to
	// check c.Disable becuase it's false (whole Table.Metrics section is nil).
	if c.final {
		return nil
	}

	util.SetEnvVars(c)

	// Disabled if explicitly disabled or endpoint not set
	if c.Disable || c.Endpoint == "" {
		c.final = true
		// Avoid divide by zero errors
		if c.Sampling.ResponseTime == 0 {
			c.Sampling.ResponseTime = 1_000_000
		}
		return nil
	}

	var err error
	c.D, err = time.ParseDuration(c.Freq)
	if err != nil {
		return err
	}
	if c.D < time.Second {
		return fmt.Errorf("invalid metrics.freq: %s; minimum value: 1s", c.Freq)
	}

	for _, f := range c.Percentiles {
		if f < 1.0 || f > 100.0 {
			return fmt.Errorf("invalid percentile: %f; valid range: [1, 100]", f)
		}
	}

	c.final = true
	return nil
}

func (c *Config) Enabled() bool {
	return !c.Disable && c.Endpoint != "" && c.final
}
