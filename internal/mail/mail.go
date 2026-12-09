// Package mail abstrae el envío de correo.
package mail

import (
	"context"
	"log/slog"
	"slices"
	"sync"
)

// Message es un correo saliente.
type Message struct {
	To      string
	Subject string
	Body    string
}

// Sender envía correos.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// maxStored limita la memoria ocupada por los mensajes conservados.
const maxStored = 1000

// MemorySender conserva en memoria los mensajes enviados. Es seguro para uso concurrente.
type MemorySender struct {
	// Logger, si no es nil, recibe además cada mensaje completo. Solo para
	// desarrollo local: el cuerpo contiene códigos de recuperación.
	Logger *slog.Logger

	mu       sync.Mutex
	messages []Message
}

// Send guarda el mensaje.
func (s *MemorySender) Send(ctx context.Context, m Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.messages) >= maxStored {
		s.messages = slices.Delete(s.messages, 0, 1)
	}
	s.messages = append(s.messages, m)
	if s.Logger != nil {
		s.Logger.Info("correo enviado", "to", m.To, "subject", m.Subject, "body", m.Body)
	}
	return nil
}

// Messages devuelve una copia de los mensajes en orden de envío.
func (s *MemorySender) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.messages)
}
