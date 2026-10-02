package rabbitmq

import (
	"GoBank/internal/shared/config"
	"fmt"
	"log"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

type Client struct {
	cfg  config.RabbitMQConfig
	conn *amqp.Connection
	mu   sync.RWMutex
	done chan struct{}
}

func NewClient(cfg config.RabbitMQConfig) (*Client, error) {
	client := &Client{
		cfg:  cfg,
		done: make(chan struct{}),
	}

	if err := client.connect(); err != nil {
		return nil, err
	}

	go client.reconnectLoop()
	return client, nil
}

func (c *Client) connect() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var err error
	for _, uri := range c.cfg.RabbitAddr() {
		conn, dialErr := amqp.Dial(uri)
		if dialErr == nil {
			c.conn = conn
			return nil
		}
		err = dialErr
	}

	return fmt.Errorf("failed to connect to any RabbitMQ node: %w", err)
}

func (c *Client) reconnectLoop() {
	for {
		c.mu.RLock()
		closeChan := c.conn.NotifyClose(make(chan *amqp.Error, 1))
		c.mu.RUnlock()

		select {
		case <-c.done:
			return
		case err := <-closeChan:
			if err != nil {
				log.Printf("[RabbitMQ] Connection lost: %v. Attempting reconnect...", err)
			}
		}

		backoff := 2 * time.Second
		for {
			select {
			case <-c.done:
				return
			default:
				time.Sleep(backoff)
				if err := c.connect(); err == nil {
					log.Println("[RabbitMQ] Reconnected successfully!")
					break
				}
				log.Printf("[RabbitMQ] Reconnect failed, retrying in %v...", backoff)
				if backoff < 30*time.Second {
					backoff *= 2
				}
			}
		}
	}
}

func (c *Client) Channel() (*amqp.Channel, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.conn == nil || c.conn.IsClosed() {
		return nil, fmt.Errorf("rabbitmq connection is closed")
	}
	return c.conn.Channel()
}

func (c *Client) Close() error {
	close(c.done)
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}
