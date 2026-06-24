package workspace

import (
	"context"
	"encoding/binary"
	"hash/fnv"
	"time"
)

func (s *DirectFSStore) CurrentViewRevision(ctx context.Context, agentID, projectID, sessionID string) (ViewRevision, error) {
	view := viewForIDs(agentID, projectID, sessionID)
	objects, err := s.List(ctx, agentID, projectID, sessionID)
	if err != nil {
		return ViewRevision{}, err
	}
	h := fnv.New64a()
	var watermark int64
	for _, obj := range objects {
		_, _ = h.Write([]byte(obj.Path))
		var buf [24]byte
		binary.LittleEndian.PutUint64(buf[0:8], uint64(obj.Size))
		binary.LittleEndian.PutUint64(buf[8:16], uint64(obj.ModTime.UnixNano()))
		_, _ = h.Write(buf[:])
		if ts := obj.ModTime.UnixNano(); ts > watermark {
			watermark = ts
		}
	}
	revision := int64(h.Sum64() & 0x7fffffffffffffff)
	return ViewRevision{
		ViewRef:   view,
		Revision:  revision,
		Watermark: unixNanoUTC(watermark),
	}, nil
}

func unixNanoUTC(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(0, v).UTC()
}
