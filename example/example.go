package main

import (
	"fmt"

	"github.com/go-telegram/bot/models"
	"github.com/soumirel/go-telegram-null-safety/wrap"
)

func main() {
	// Пример: получение текста сообщения через null-safe обёртку
	// Вместо многоуровневой проверки nil:
	//   if update != nil && update.Message != nil { text = update.Message.Text }
	// можно писать:
	//   text := wrap.Update(update).GetMessage().GetText()

	// Создаём тестовый update с сообщением
	update := &models.Update{
		ID: 1,
		Message: &models.Message{
			ID:   100,
			Date: 1234567890,
			Chat: models.Chat{ID: 42, Type: "private"},
			Text: "Hello, World!",
			From: &models.User{ID: 1, IsBot: false, FirstName: "User"},
		},
	}

	// Null-safe доступ в стиле gRPC: update.GetMessage().GetText()
	text := wrap.Update(update).GetMessage().GetText()
	fmt.Println("Text:", text)

	// Даже при nil update или nil message — без паники
	emptyText := wrap.Update(nil).GetMessage().GetText()
	fmt.Println("Empty update text:", emptyText)

	updateNoMessage := &models.Update{ID: 2, Message: nil}
	noMsgText := wrap.Update(updateNoMessage).GetMessage().GetText()
	fmt.Println("Update without message text:", noMsgText)

	// Цепочка вызовов: update -> message -> from -> first name
	firstName := wrap.Update(update).GetMessage().GetFrom().GetFirstName()
	fmt.Println("From:", firstName)

	// Chained access on nil - no panic
	nilChain := wrap.Update(nil).GetMessage().GetFrom().GetUsername()
	fmt.Println("Nil chain result:", nilChain)
}
