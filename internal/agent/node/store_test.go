package node

import (
	"testing"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
)

// paho's resume sets Dup on the PUBLISH it gets from the store while its outgoing worker may be
// writing the one it was handed by Publish (a data race, CI 2026-12-12). The store hands resume
// a copy, so the packet being written is never touched.
func TestCopyStoreGivesResumeItsOwnPublish(t *testing.T) {
	s := &copyStore{mqtt.NewMemoryStore()}
	s.Open()
	defer s.Close()
	pub := packets.NewControlPacket(packets.Publish).(*packets.PublishPacket)
	pub.Qos, pub.MessageID, pub.TopicName, pub.Payload = 1, 7, "t", []byte("x")
	s.Put("o.7", pub)

	got, ok := s.Get("o.7").(*packets.PublishPacket)
	if !ok || got == pub {
		t.Fatalf("Get returned %T %p; want a copy of %p", got, got, pub)
	}
	got.Dup = true // what resume does
	if pub.Dup {
		t.Fatal("setting Dup on the copy changed the packet being sent")
	}
	if got.TopicName != "t" || string(got.Payload) != "x" || got.MessageID != 7 {
		t.Fatalf("copy = %+v", got)
	}
}
