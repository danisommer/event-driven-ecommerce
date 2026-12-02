// Comando promocoes sobe o microsserviço de promoções.
//
//	go run ./cmd/promocoes
//
// Consome interesse.promocao e interesse.cancelado da exchange eCommerce e
// guarda as inscrições no SQLite (PROMOCOES_BANCO). A cada
// PROMOCOES_INTERVALO gera uma promoção e publica promocao.gerada com os
// e-mails inscritos na categoria.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"ecommerce/internal/comum/cripto"
	"ecommerce/internal/comum/evento"
	"ecommerce/internal/comum/mensageria"
	"ecommerce/internal/comum/rest"
	"ecommerce/internal/servicos/promocoes"
)

const (
	bancoPadrao     = "promocoes.db"
	intervaloPadrao = "2m"
)

func main() {
	log.SetPrefix("[promocoes] ")
	log.SetFlags(log.Ltime)

	ctx, parar := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer parar()

	if err := executar(ctx); err != nil {
		log.Fatalf("erro: %v", err)
	}
	log.Println("encerrado")
}

func executar(ctx context.Context) error {
	intervalo, err := lerIntervalo()
	if err != nil {
		return err
	}

	chaveiro, err := cripto.CarregarChaveiro(mensageria.DiretorioChaves(), evento.ServicoPromocoes)
	if err != nil {
		return err
	}

	repositorio, err := promocoes.AbrirRepositorio(rest.Ambiente("PROMOCOES_BANCO", bancoPadrao))
	if err != nil {
		return err
	}
	defer repositorio.Fechar()

	conexao, err := mensageria.Conectar(mensageria.URLBroker())
	if err != nil {
		return err
	}
	defer conexao.Fechar()

	if err := conexao.DeclararExchanges(); err != nil {
		return err
	}

	publicador := mensageria.NovoPublicador(conexao, chaveiro)
	servico := promocoes.NovoServico(repositorio, publicador, intervalo)

	consumidor, err := mensageria.NovoConsumidor(conexao, evento.FilaPromocoes, chaveiro)
	if err != nil {
		return err
	}

	err = consumidor.Vincular(evento.ExchangeECommerce,
		evento.InteressePromocao,
		evento.InteresseCancelado,
	)
	if err != nil {
		return err
	}

	erros := make(chan error, 2)
	go func() { erros <- consumidor.Consumir(ctx, servico.Tratar) }()
	go func() { erros <- servico.EnviarPromocoes(ctx) }()

	if err := <-erros; err != nil {
		return err
	}
	return <-erros
}

// lerIntervalo lê PROMOCOES_INTERVALO no formato de duração do Go (30s, 2m).
func lerIntervalo() (time.Duration, error) {
	bruto := rest.Ambiente("PROMOCOES_INTERVALO", intervaloPadrao)
	intervalo, err := time.ParseDuration(bruto)
	if err != nil || intervalo <= 0 {
		return 0, fmt.Errorf("PROMOCOES_INTERVALO=%q inválido: use algo como 30s ou 2m", bruto)
	}
	return intervalo, nil
}
