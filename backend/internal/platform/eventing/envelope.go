package eventing

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	maxEventPayloadBytes = 1 << 20
	maxMetadataEntries   = 32
	maxMetadataValueSize = 1024
)

var (
	eventTypePattern   = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
	namePattern        = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
	metadataKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
	uuidPattern        = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
)

// Envelope is the transport-neutral, versioned representation of an internal
// Integration Event. Payload is JSON, never a module Domain object. Event IDs
// are UUIDs; SequenceNumber is assigned by the PostgreSQL appender and is
// strictly increasing within one aggregate.
type Envelope struct {
	EventID        string            `json:"event_id"`
	EventType      string            `json:"event_type"`
	EventVersion   int               `json:"event_version"`
	Producer       string            `json:"producer"`
	AggregateType  string            `json:"aggregate_type"`
	AggregateID    string            `json:"aggregate_id"`
	OccurredAt     time.Time         `json:"occurred_at"`
	SequenceNumber int64             `json:"sequence_number"`
	Payload        json.RawMessage   `json:"payload"`
	Metadata       map[string]string `json:"metadata"`
	CorrelationID  string            `json:"correlation_id,omitempty"`
	CausationID    string            `json:"causation_id,omitempty"`
}

// NewEnvelope builds a valid envelope and serializes payload to JSON. Callers
// should pass an integration DTO or another JSON-safe value, not a Domain
// entity. The event version is explicit and must be increased for incompatible
// payload changes.
func NewEnvelope(eventType string, version int, producer, aggregateType, aggregateID string, payload any) (Envelope, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return Envelope{}, fmt.Errorf("%w: encode payload: %v", ErrInvalidEnvelope, err)
	}
	eventID, err := newUUID()
	if err != nil {
		return Envelope{}, err
	}
	envelope := Envelope{
		EventID:       eventID,
		EventType:     eventType,
		EventVersion:  version,
		Producer:      producer,
		AggregateType: aggregateType,
		AggregateID:   aggregateID,
		OccurredAt:    time.Now().UTC(),
		Payload:       encoded,
		Metadata:      map[string]string{},
	}
	if err := envelope.Validate(); err != nil {
		return Envelope{}, err
	}
	return envelope, nil
}

// Validate checks the stable envelope contract before persistence or dispatch.
// Version compatibility is consumer-specific and is checked by Registry.
func (e Envelope) Validate() error {
	invalid := func(reason string) error {
		return fmt.Errorf("%w: %s", ErrInvalidEnvelope, reason)
	}
	if !uuidPattern.MatchString(e.EventID) {
		return invalid("event_id must be a UUID")
	}
	if !eventTypePattern.MatchString(e.EventType) {
		return invalid("event_type must be a dotted lowercase identifier")
	}
	if e.EventVersion <= 0 {
		return invalid("event_version must be positive")
	}
	if !namePattern.MatchString(e.Producer) {
		return invalid("producer must be a non-empty lowercase identifier")
	}
	if strings.TrimSpace(e.AggregateType) == "" || len(e.AggregateType) > 128 {
		return invalid("aggregate_type must contain 1 to 128 characters")
	}
	if strings.TrimSpace(e.AggregateID) == "" || len(e.AggregateID) > 256 {
		return invalid("aggregate_id must contain 1 to 256 characters")
	}
	if e.OccurredAt.IsZero() {
		return invalid("occurred_at is required")
	}
	if e.SequenceNumber < 0 {
		return invalid("sequence_number cannot be negative")
	}
	payload := strings.TrimSpace(string(e.Payload))
	if len(payload) == 0 || len(payload) > maxEventPayloadBytes || payload[0] != '{' {
		return invalid("payload must be a JSON object no larger than 1 MiB")
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(e.Payload, &object); err != nil || object == nil {
		return invalid("payload must be a valid JSON object")
	}
	if e.CausationID != "" && !uuidPattern.MatchString(e.CausationID) {
		return invalid("causation_id must be a UUID when supplied")
	}
	if e.CorrelationID != "" && (strings.TrimSpace(e.CorrelationID) == "" || len(e.CorrelationID) > 128) {
		return invalid("correlation_id must contain 1 to 128 characters")
	}
	if len(e.Metadata) > maxMetadataEntries {
		return invalid("metadata contains too many entries")
	}
	for key, value := range e.Metadata {
		if !metadataKeyPattern.MatchString(key) {
			return invalid("metadata keys must be lowercase identifiers")
		}
		if len(value) > maxMetadataValueSize {
			return invalid("metadata values cannot exceed 1024 bytes")
		}
	}
	return nil
}

func newUUID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("eventing: generate UUID: %w", err)
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	encoded := make([]byte, 36)
	hex.Encode(encoded[0:8], raw[0:4])
	encoded[8] = '-'
	hex.Encode(encoded[9:13], raw[4:6])
	encoded[13] = '-'
	hex.Encode(encoded[14:18], raw[6:8])
	encoded[18] = '-'
	hex.Encode(encoded[19:23], raw[8:10])
	encoded[23] = '-'
	hex.Encode(encoded[24:36], raw[10:16])
	return string(encoded), nil
}
