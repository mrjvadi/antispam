package sybil

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	joinsProcessed = promauto.NewCounter(prometheus.CounterOpts{
		Name: "sybil_joins_processed_total",
		Help: "Join events processed by sybil-detection",
	})

	raidDetections = promauto.NewCounter(prometheus.CounterOpts{
		Name: "sybil_raid_detections_total",
		Help: "Times a raid was detected and lockdown triggered",
	})
)
