// Package config загружает конфигурацию основного сервиса из переменных
// окружения. Пакет используется только на уровне сборки (cmd/app).
package config

import (
	"fmt"
	"os"
)

// RabbitMQ содержит параметры подключения к брокеру и адрес exchange для outbox-relay.
type RabbitMQ struct {
	URL      string
	Exchange string
}

// Config — полная конфигурация сервиса.
type Config struct {
	RabbitMQ RabbitMQ
}

// Load читает конфигурацию из окружения и проверяет её.
func Load() (Config, error) {
	rmq := loadRabbitMQ()

	cfg := Config{RabbitMQ: rmq}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func loadRabbitMQ() RabbitMQ {
	cfg := RabbitMQ{
		URL:      os.Getenv("NOTIFICATION_RABBITMQ_URL"),
		Exchange: os.Getenv("NOTIFICATION_RABBITMQ_EXCHANGE"),
	}

	return cfg
}

func (c Config) validate() error {
	if c.RabbitMQ.URL == "" {
		return fmt.Errorf("config: пустой NOTIFICATION_RABBITMQ_URL")
	}
	if c.RabbitMQ.Exchange == "" {
		return fmt.Errorf("config: пустой NOTIFICATION_RABBITMQ_EXCHANGE")
	}
	return nil
}
