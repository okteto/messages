// Package queue publishes to and consumes from the queue of the delivery
// domain. The queue lives in the vhost of the domain, and only the components
// of the domain use it.
package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/okteto/messages/delivery/internal/baggage"
)

// Name is the queue where delivery-api publishes the messages to deliver.
const Name = "send"

// Delivery is the payload of the queue. The message itself lives in the database.
type Delivery struct {
	MessageID string `json:"message_id"`
}

func open(url string) (*amqp.Connection, *amqp.Channel, error) {
	conn, err := amqp.Dial(url)
	if err != nil {
		return nil, nil, err
	}
	ch, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	if _, err := ch.QueueDeclare(Name, true, false, false, false, nil); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return conn, ch, nil
}

// Publisher publishes deliveries, reconnecting to the broker when it has to.
type Publisher struct {
	url string

	mu   sync.Mutex
	conn *amqp.Connection
	ch   *amqp.Channel
}

func NewPublisher(url string) *Publisher {
	return &Publisher{url: url}
}

// Publish publishes a delivery. It copies the baggage header of ctx into the
// headers of the message, so the consumer can keep propagating it.
func (p *Publisher) Publish(ctx context.Context, d Delivery) error {
	body, err := json.Marshal(d)
	if err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	// One retry covers a connection that the broker closed since the last publish.
	for attempt := 1; ; attempt++ {
		err = p.publish(ctx, body)
		if err == nil || attempt == 2 {
			return err
		}
		p.reset()
	}
}

func (p *Publisher) publish(ctx context.Context, body []byte) error {
	if p.ch == nil || p.conn.IsClosed() {
		conn, ch, err := open(p.url)
		if err != nil {
			return fmt.Errorf("broker not reachable: %w", err)
		}
		if err := ch.Confirm(false); err != nil {
			_ = conn.Close()
			return err
		}
		p.conn, p.ch = conn, ch
	}

	headers := amqp.Table{}
	if value := baggage.FromContext(ctx); value != "" {
		headers[baggage.Header] = value
	}
	confirmation, err := p.ch.PublishWithDeferredConfirmWithContext(ctx, "", Name, true, false, amqp.Publishing{
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent,
		Headers:      headers,
		Body:         body,
	})
	if err != nil {
		return err
	}
	acked, err := confirmation.WaitContext(ctx)
	if err != nil {
		return err
	}
	if !acked {
		return fmt.Errorf("the broker rejected the message")
	}
	return nil
}

func (p *Publisher) reset() {
	if p.conn != nil {
		_ = p.conn.Close()
	}
	p.conn, p.ch = nil, nil
}

func (p *Publisher) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reset()
}

// Consume calls handle for every delivery of the queue until ctx is done,
// reconnecting to the broker when it has to. A delivery is acknowledged when
// handle returns nil, and goes back to the queue otherwise. The context that
// handle receives carries the baggage header of the message.
func Consume(ctx context.Context, url string, handle func(context.Context, Delivery) error) error {
	for {
		err := consume(ctx, url, handle)
		if ctx.Err() != nil {
			return nil
		}
		slog.Warn("consumer stopped, reconnecting", "error", err)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(3 * time.Second):
		}
	}
}

func consume(ctx context.Context, url string, handle func(context.Context, Delivery) error) error {
	conn, ch, err := open(url)
	if err != nil {
		return fmt.Errorf("broker not reachable: %w", err)
	}
	defer conn.Close()

	if err := ch.Qos(10, 0, false); err != nil {
		return err
	}
	deliveries, err := ch.ConsumeWithContext(ctx, Name, "", false, false, false, false, nil)
	if err != nil {
		return err
	}
	slog.Info("consuming", "queue", Name)

	for d := range deliveries {
		var delivery Delivery
		if err := json.Unmarshal(d.Body, &delivery); err != nil || delivery.MessageID == "" {
			slog.Error("dropping a malformed delivery", "body", string(d.Body))
			_ = d.Ack(false)
			continue
		}

		value, _ := d.Headers[baggage.Header].(string)
		if err := handle(baggage.NewContext(ctx, value), delivery); err != nil {
			slog.Error("delivery failed, back to the queue", "message", delivery.MessageID, "error", err)
			time.Sleep(time.Second)
			_ = d.Nack(false, true)
			continue
		}
		_ = d.Ack(false)
	}
	return fmt.Errorf("the connection to the broker closed")
}
