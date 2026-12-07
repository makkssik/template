package kafka

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/makkssik/template/internal/domain/trip"
)

func TestCompletedRecord(t *testing.T) {
	finished := time.Date(2026, 8, 24, 12, 18, 0, 0, time.UTC)
	completedTrip := trip.Trip{
		TripID: uuid.New(), DriverID: uuid.New(), UserID: uuid.New(),
		StartedAt: finished.Add(-18 * time.Minute), FinishedAt: &finished, Price: 1450,
	}
	const topic = "trip.events.v1"
	record, err := completedRecord(completedTrip, topic)
	if err != nil {
		t.Fatal(err)
	}
	if record.Topic != topic || string(record.Key) != completedTrip.TripID.String() {
		t.Fatalf("topic/key = %q/%q, want %q/%q", record.Topic, record.Key, topic, completedTrip.TripID)
	}

	headers := make(map[string]string)
	for _, h := range record.Headers {
		headers[h.Key] = string(h.Value)
	}
	if got := headers["content-type"]; got != "application/json" {
		t.Errorf("content-type = %q, want application/json", got)
	}
	if got := headers["event_type"]; got != "trip.completed" {
		t.Errorf("event_type header = %q, want trip.completed", got)
	}
	id, err := uuid.Parse(headers["event_id"])
	if err != nil || id == uuid.Nil {
		t.Fatalf("event_id header must contain a non-zero UUID, got %q", headers["event_id"])
	}

	var body map[string]any
	decoder := json.NewDecoder(bytes.NewReader(record.Value))
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil {
		t.Fatal(err)
	}
	wantFields := map[string]any{
		"event_id":    headers["event_id"],
		"event_type":  "trip.completed",
		"trip_id":     completedTrip.TripID.String(),
		"driver_id":   completedTrip.DriverID.String(),
		"user_id":     completedTrip.UserID.String(),
		"price":       json.Number("1450"),
		"started_at":  "2026-08-24T12:00:00Z",
		"finished_at": "2026-08-24T12:18:00Z",
	}
	for field, want := range wantFields {
		if got := body[field]; got != want {
			t.Errorf("body[%q] = %v, want %v", field, got, want)
		}
	}
	rawTime, ok := body["occurred_at"].(string)
	if !ok {
		t.Fatalf("body[occurred_at] must be a timestamp, got %v", body["occurred_at"])
	}
	at, err := time.Parse(time.RFC3339Nano, rawTime)
	if err != nil || at.IsZero() {
		t.Errorf("invalid occurred_at: %q", rawTime)
	}
}
