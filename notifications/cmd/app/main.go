package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	amqp "github.com/rabbitmq/amqp091-go"
	"gitlab.nordclan/multistack-go/graduation-work-4/config"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("загрузка конфигурации: %v", err)
	}

	// Подключение к RabbitMQ
	conn, err := amqp.Dial(cfg.RabbitMQ.URL)
	if err != nil {
		log.Fatalf("не удалось подключиться к RabbitMQ: %v", err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			log.Printf("ошибка закрытия соединения с RabbitMQ: %v", err)
		}
	}()

	ch, err := conn.Channel()
	if err != nil {
		log.Fatalf("не удалось открыть канал: %v", err)
	}
	defer func() {
		if err := ch.Close(); err != nil {
			log.Printf("ошибка закрытия канала RabbitMQ: %v", err)
		}
	}()

	// Объявляем очередь (durable, т.к. exchange тоже durable)
	queueName := "notifications"
	q, err := ch.QueueDeclare(
		queueName,
		true,  // durable
		false, // autoDelete
		false, // exclusive
		false, // noWait
		nil,
	)
	if err != nil {
		log.Fatalf("ошибка объявления очереди: %v", err)
	}

	// Привязываем очередь к exchange с routing key "#" (ловит все события)
	exchangeName := cfg.RabbitMQ.Exchange
	err = ch.QueueBind(
		q.Name,
		"#", // topic exchange: "#" ловит все routing keys
		exchangeName,
		false,
		nil,
	)
	if err != nil {
		log.Fatalf("ошибка привязки очереди к exchange: %v", err)
	}

	// Подписываемся на сообщения
	msgs, err := ch.Consume(
		q.Name,
		"",    // consumer tag
		false, // autoAck = false (подтверждаем вручную)
		false, // exclusive
		false, // noLocal
		false, // noWait
		nil,
	)
	if err != nil {
		log.Fatalf("ошибка подписки на очередь: %v", err)
	}

	// Graceful shutdown
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Println("Ожидание сообщений... (Ctrl+C для выхода)")

	for {
		select {
		case <-ctx.Done():
			fmt.Println("\nЗавершение работы...")
			return
		case msg := <-msgs:
			// Формат: "событие" "тело"
			fmt.Printf("%q %s\n", msg.RoutingKey, string(msg.Body))

			// Подтверждаем обработку
			if err := msg.Ack(false); err != nil {
				log.Printf("ошибка подтверждения сообщения: %v", err)
			}
		}
	}
}
