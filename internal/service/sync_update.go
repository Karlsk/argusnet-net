package service

import (
	"errors"
	"fmt"

	"gitlab.com/pml/network-digital-twin/internal/connector"
	"gitlab.com/pml/network-digital-twin/internal/normalizer"
	"gitlab.com/pml/network-digital-twin/internal/schema"
)

// normalizeUpdate 保留有效行。校验错误可能含原始字段值，只汇总首个失败行号和原因类别。
func (s *SyncService) normalizeUpdate(event SyncEvent) ([]normalizer.NormalizedResource, string) {
	var normalized []normalizer.NormalizedResource
	var firstFailure string
	for i, data := range event.Data {
		norm, err := s.normalizer.Normalize(connector.Resource{Kind: event.EntityType, Properties: data})
		if err == nil {
			normalized = append(normalized, *norm)
			continue
		}
		if firstFailure != "" {
			continue
		}
		reason := "invalid resource"
		if errors.Is(err, schema.ErrSchemaNotFound) {
			reason = "unknown entity type"
		}
		firstFailure = fmt.Sprintf("row %d: %s", i+1, reason)
	}
	return normalized, firstFailure
}
