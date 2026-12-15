package notify

import (
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // imagem distroless não tem /usr/share/zoneinfo

	"github.com/AuroNet0/fiapx/internal/queue"
)

// saoPaulo é o fuso usado nas datas dos e-mails.
var saoPaulo = mustLoadLocation("America/Sao_Paulo")

func mustLoadLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(fmt.Sprintf("notify: carregar fuso %s: %v", name, err)) // tzdata está embutido
	}
	return loc
}

// FailedVideoEmail monta o e-mail avisando que o vídeo não foi processado. O
// motivo (ev.Error) já é a mensagem amigável gravada pelo worker; o nome do
// arquivo vem do usuário e é limpo antes de ir para o assunto.
func FailedVideoEmail(ev queue.FailedMessage) (Message, error) {
	to, err := ParseRecipient(ev.UserEmail)
	if err != nil {
		return Message{}, err
	}
	name := strings.TrimSpace(HeaderSafe(ev.OriginalName))
	if name == "" {
		name = "(sem nome)"
	}
	reason := strings.TrimSpace(HeaderSafe(ev.Error))
	if reason == "" {
		reason = "Não foi possível processar o vídeo."
	}
	when := ev.FailedAt
	if when.IsZero() {
		when = time.Now()
	}

	var b strings.Builder
	b.WriteString("Olá,\n\n")
	b.WriteString("Não foi possível processar o vídeo que você enviou ao FIAP X.\n\n")
	fmt.Fprintf(&b, "Arquivo: %s\n", name)
	fmt.Fprintf(&b, "Data/hora: %s (horário de Brasília)\n", when.In(saoPaulo).Format("02/01/2006 15:04:05"))
	fmt.Fprintf(&b, "Motivo: %s\n", reason)
	fmt.Fprintf(&b, "ID do vídeo: %s\n\n", ev.VideoID)
	b.WriteString("O que fazer: envie o vídeo novamente. Se o problema continuar, confira se o\n")
	b.WriteString("arquivo abre normalmente no seu computador e se está em um formato suportado.\n\n")
	b.WriteString("Esta é uma mensagem automática, não é preciso respondê-la.\n")
	b.WriteString("Equipe FIAP X\n")

	return Message{
		To:      to,
		Subject: "FIAP X: não foi possível processar o vídeo " + name,
		Body:    b.String(),
	}, nil
}
