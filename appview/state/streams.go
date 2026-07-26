package state

import (
	"context"

	"tangled.org/core/appview/cache"
	"tangled.org/core/appview/config"
	ec "tangled.org/core/eventconsumer"
	"tangled.org/core/eventconsumer/cursor"
	"tangled.org/core/log"
)

func bootstrapStream(
	ctx context.Context,
	name string,
	kind ec.Kind,
	hosts []string,
	redisAddr string,
	streamCfg config.ConsumerConfig,
	processFn ec.ProcessFunc,
) *ec.Consumer {
	logger := log.SubLogger(log.FromContext(ctx), name)

	redisCache := cache.New(redisAddr)
	cursorStore := cursor.NewRedisCursorStore(redisCache)

	srcs := make(map[ec.Source]struct{}, len(hosts))
	for _, h := range hosts {
		src := streamSource(kind, h)
		ec.MigrateLegacyCursor(&cursorStore, src)
		srcs[src] = struct{}{}
	}

	return ec.NewConsumer(ec.ConsumerConfig{
		Sources:           srcs,
		ProcessFunc:       processFn,
		RetryInterval:     streamCfg.RetryInterval,
		MaxRetryInterval:  streamCfg.MaxRetryInterval,
		ConnectionTimeout: streamCfg.ConnectionTimeout,
		WorkerCount:       streamCfg.WorkerCount,
		QueueSize:         streamCfg.QueueSize,
		Logger:            logger,
		CursorStore:       &cursorStore,
	})
}

func streamSource(kind ec.Kind, host string) ec.Source {
	switch kind {
	case ec.KindKnot:
		return ec.NewKnotSource(host)
	case ec.KindSpindle:
		return ec.NewSpindleSource(host)
	default:
		return ec.Source{Kind: kind, Host: host}
	}
}
