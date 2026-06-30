package tools

import (
	"encoding/json"
	"strings"
)

type toolSchemaProperty struct {
	Name        string
	Type        string
	Description string
}

type orderedToolSchema struct {
	Properties []toolSchemaProperty
	Required   []string
}

func (s orderedToolSchema) MarshalJSON() ([]byte, error) {
	properties, err := marshalOrderedProperties(s.Properties)
	if err != nil {
		return nil, err
	}

	ordering := make([]string, 0, len(s.Properties))
	for _, prop := range s.Properties {
		ordering = append(ordering, prop.Name)
	}
	return json.Marshal(struct {
		Type             string          `json:"type"`
		Properties       json.RawMessage `json:"properties"`
		Required         []string        `json:"required"`
		PropertyOrdering []string        `json:"propertyOrdering"`
	}{
		Type:             "object",
		Properties:       properties,
		Required:         s.Required,
		PropertyOrdering: ordering,
	})
}

func marshalOrderedProperties(properties []toolSchemaProperty) (json.RawMessage, error) {
	items := make([]string, 0, len(properties))
	for _, prop := range properties {
		propertyJSON, err := json.Marshal(struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		}{
			Type:        prop.Type,
			Description: prop.Description,
		})
		if err != nil {
			return nil, err
		}
		nameJSON, err := json.Marshal(prop.Name)
		if err != nil {
			return nil, err
		}
		items = append(items, string(nameJSON)+":"+string(propertyJSON))
	}
	return json.RawMessage("{" + strings.Join(items, ",") + "}"), nil
}
