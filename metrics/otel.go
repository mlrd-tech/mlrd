// Copyright 2026 17468296 Canada Inc., DBA mlrd.tech
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	og "go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
)

type OtelClient struct {
	exp *og.Exporter
	res *resource.Resource
	set attribute.Set
}

func NewOtelClient(tableName string) (*OtelClient, error) {
	grpcExpOpt := []og.Option{
		og.WithEndpoint("localhost:4317"),
		og.WithInsecure(),
	}
	exp, err := og.New(context.Background(), grpcExpOpt...)
	if err != nil {
		return nil, err
	}
	c := &OtelClient{
		exp: exp,
		res: resource.Default(),
	}
	if tableName != "" {
		c.set = attribute.NewSet(
			attribute.String("table_name", tableName),
		)
	}
	return c, nil
}

func (oc *OtelClient) Send(ctx context.Context, r Report) error {
	now := time.Now()
	metrics := make([]metricdata.Metrics, len(r.Counters)+len(r.Gauges))
	i := 0

	for name, value := range r.Counters {
		metrics[i] = metricdata.Metrics{
			Name: name,
			Data: metricdata.Sum[int64]{
				IsMonotonic: true,
				Temporality: metricdata.CumulativeTemporality,
				DataPoints: []metricdata.DataPoint[int64]{
					{
						Time:       now,
						Value:      value,
						Attributes: oc.set,
					},
				},
			},
		}
		i++
	}

	for name, value := range r.Gauges {
		metrics[i] = metricdata.Metrics{
			Name: name,
			Data: metricdata.Gauge[int64]{
				DataPoints: []metricdata.DataPoint[int64]{
					{
						Time:       now,
						Value:      value,
						Attributes: oc.set,
					},
				},
			},
		}
		i++
	}

	rm := metricdata.ResourceMetrics{
		Resource:     oc.res,
		ScopeMetrics: []metricdata.ScopeMetrics{{Metrics: metrics}},
	}

	return oc.exp.Export(ctx, &rm)
}
