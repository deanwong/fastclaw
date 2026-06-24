package cron

import "strings"

const defaultDueCronJobBatchSize = 500

func (s *Scheduler) SetInstanceID(id string) {
	if strings.TrimSpace(id) == "" {
		return
	}
	s.instanceID = id
}

func (s *Scheduler) SetDueBatchSize(n int) {
	if n <= 0 {
		return
	}
	s.dueBatch = n
}

func (s *Scheduler) dueBatchSize() int {
	if s.dueBatch <= 0 {
		return defaultDueCronJobBatchSize
	}
	return s.dueBatch
}
