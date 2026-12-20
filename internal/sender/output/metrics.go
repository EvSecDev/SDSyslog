package output

import (
	"sdsyslog/internal/logctx"
	"sdsyslog/internal/metrics"
	"sync/atomic"
	"time"
)

type MetricStorage struct {
	TotalPackets   atomic.Uint64
	SumPacketBytes atomic.Uint64
	MaxPacketBytes atomic.Uint64
	Dropped        atomic.Uint64
	RateLimited    atomic.Uint64
}

// Metric Names
const (
	MTSentPackets        string = "total_sent_packets"
	MTSumPktSizes        string = "sum_packet_size"
	MTMaxPktSize         string = "maximum_packet_size"
	MTRateLimitedPackets string = "rate_limited_packets"
)

func (instance *Instance) CollectMetrics(interval time.Duration) (collection []*metrics.Metric) {
	if instance == nil {
		return
	}

	namespace := logctx.GetTagList(instance.ctx)

	// Read and clear
	totalPkts := instance.Metrics.TotalPackets.Swap(0)
	sumPktSizeB := instance.Metrics.SumPacketBytes.Swap(0)
	maxPktSizeB := instance.Metrics.MaxPacketBytes.Swap(0)
	dropped := instance.Metrics.Dropped.Swap(0)
	rateLimited := instance.Metrics.RateLimited.Swap(0)

	// Record read time
	recordTime := time.Now()

	collection = []*metrics.Metric{
		{
			Name:        MTSentPackets,
			Description: "Total packets sent in the interval",
			Namespace:   namespace,
			Value: metrics.MetricValue{
				Raw:      totalPkts,
				Unit:     "count",
				Interval: interval,
			},
			Type:      metrics.Gauge,
			Timestamp: recordTime,
		},
		{
			Name:        MTSumPktSizes,
			Description: "Total size of all packets sent in the interval",
			Namespace:   namespace,
			Value: metrics.MetricValue{
				Raw:      sumPktSizeB,
				Unit:     "bytes",
				Interval: interval,
			},
			Type:      metrics.Gauge,
			Timestamp: recordTime,
		},
		{
			Name:        MTMaxPktSize,
			Description: "Maximum (seen) size across all packets sent in the interval",
			Namespace:   namespace,
			Value: metrics.MetricValue{
				Raw:      maxPktSizeB,
				Unit:     "bytes",
				Interval: interval,
			},
			Type:      metrics.Gauge,
			Timestamp: recordTime,
		},
		{
			Name:        metrics.MTDropped,
			Description: metrics.DescDropped,
			Namespace:   namespace,
			Value: metrics.MetricValue{
				Raw:      dropped,
				Unit:     "count",
				Interval: interval,
			},
			Type:      metrics.Counter,
			Timestamp: recordTime,
		},
		{
			Name:        MTRateLimitedPackets,
			Description: "Regular-lane packets that waited for a rate limit token",
			Namespace:   namespace,
			Value: metrics.MetricValue{
				Raw:      rateLimited,
				Unit:     "count",
				Interval: interval,
			},
			Type:      metrics.Counter,
			Timestamp: recordTime,
		},
	}

	return
}
