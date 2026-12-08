package nats

import (
	"context"

	"github.com/nats-io/nats.go"
)

type JetStreamClient struct {
	Conn *nats.Conn
	JS   nats.JetStreamContext
}

func Connect(url string) (*JetStreamClient, error) {
	nc, err := nats.Connect(url)
	if err != nil {
		return nil, err
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return nil, err
	}
	_, _ = js.AddStream(&nats.StreamConfig{
		Name:     "PAYMENTS",
		Subjects: []string{"payments.events.>"},
	})
	return &JetStreamClient{Conn: nc, JS: js}, nil
}

func (c *JetStreamClient) Publish(_ context.Context, subject string, data []byte) error {
	_, err := c.JS.Publish(subject, data)
	return err
}

func (c *JetStreamClient) Close() {
	if c.Conn != nil {
		c.Conn.Drain()
		c.Conn.Close()
	}
}
