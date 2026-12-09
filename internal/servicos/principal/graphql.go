package principal

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/graph-gophers/graphql-go"

	"ecommerce/internal/comum/evento"
	"ecommerce/internal/comum/gql"
)

const esquemaGraphQL = `
schema {
	query: Query
	mutation: Mutation
	subscription: Subscription
}

scalar Time

type Query {
	"Produtos com saldo, consultados no MS Estoque."
	produtos: [Produto!]!
	"Pedidos do cliente, na ordem em que foram criados."
	pedidos(clienteId: ID!): [Pedido!]!
}

type Mutation {
	criarPedido(clienteId: ID!, cliente: String, itens: [ItemPedidoInput!]!): Pedido!
	cancelarPedido(id: ID!, clienteId: ID!): Pedido!
	"Substitui as categorias de interesse do e-mail."
	registrarInteresse(email: String!, categorias: [String!]!): Interesse!
	cancelarInteresse(email: String!): InteresseCancelado!
}

type Subscription {
	"Cada mudança de estado dos pedidos do cliente."
	pedidoAtualizado(clienteId: ID!): Pedido!
	"Cada promoção gerada numa categoria em que o e-mail está inscrito."
	promocaoGerada(email: String!): Promocao!
}

input ItemPedidoInput {
	produtoId: ID!
	quantidade: Int!
}

type Produto {
	id: ID!
	nome: String!
	categoria: String!
	preco: Float!
	precoOriginal: Float
	quantidade: Int!
}

type ItemPedido {
	produtoId: ID!
	nome: String!
	quantidade: Int!
	precoUnitario: Float!
}

type Marca {
	quando: Time!
	status: String!
	detalhe: String!
}

type Pedido {
	id: ID!
	clienteId: ID!
	cliente: String!
	itens: [ItemPedido!]!
	total: Float!
	"aguardando_estoque, estoque_confirmado, aguardando_pagamento, pagamento_aprovado, enviado, sem_estoque, pagamento_recusado ou cancelado."
	status: String!
	detalhe: String!
	urlCheckout: String
	criadoEm: Time!
	historico: [Marca!]!
}

type Interesse {
	email: String!
	categorias: [String!]!
}

type InteresseCancelado {
	email: String!
}

type Promocao {
	produtoId: ID!
	nome: String!
	categoria: String!
	precoDe: Float!
	precoPor: Float!
	desconto: Int!
	validaAte: Time!
}
`

// NovoHandler monta o endpoint POST /graphql consumido pelo frontend, com
// CORS liberado para as origens informadas.
func NovoHandler(servico *Servico, notificacoes *Notificacoes, origens []string) http.Handler {
	r := &raiz{servico: servico, notificacoes: notificacoes}
	schema := graphql.MustParseSchema(esquemaGraphQL, r, graphql.UseStringDescriptions())

	mux := http.NewServeMux()
	mux.Handle("POST /graphql", gql.NovoHandler(schema))
	return comCORS(origens, mux)
}

type raiz struct {
	servico      *Servico
	notificacoes *Notificacoes
}

type itemPedidoInput struct {
	ProdutoID  graphql.ID
	Quantidade int32
}

func (r *raiz) Produtos(ctx context.Context) ([]*produtoGQL, error) {
	produtos, err := r.servico.Produtos(ctx)
	if err != nil {
		return nil, falha(err)
	}
	return converter(produtos, func(p Produto) *produtoGQL { return &produtoGQL{p} }), nil
}

func (r *raiz) Pedidos(args struct{ ClienteID graphql.ID }) ([]*pedidoGQL, error) {
	clienteID, err := exigirClienteID(args.ClienteID)
	if err != nil {
		return nil, err
	}
	return converter(r.servico.PedidosDoCliente(clienteID), novoPedidoGQL), nil
}

func (r *raiz) CriarPedido(ctx context.Context, args struct {
	ClienteID graphql.ID
	Cliente   *string
	Itens     []itemPedidoInput
}) (*pedidoGQL, error) {
	itens := converter(args.Itens, func(i itemPedidoInput) ItemSolicitado {
		return ItemSolicitado{ProdutoID: string(i.ProdutoID), Quantidade: int(i.Quantidade)}
	})

	pedido, err := r.servico.CriarPedido(ctx, string(args.ClienteID), valorOuVazio(args.Cliente), itens)
	if err != nil {
		return nil, falha(err)
	}
	return novoPedidoGQL(pedido), nil
}

func (r *raiz) CancelarPedido(ctx context.Context, args struct {
	ID        graphql.ID
	ClienteID graphql.ID
}) (*pedidoGQL, error) {
	pedido, err := r.servico.CancelarPedido(ctx, string(args.ID), string(args.ClienteID))
	if err != nil {
		return nil, falha(err)
	}
	return novoPedidoGQL(pedido), nil
}

func (r *raiz) RegistrarInteresse(ctx context.Context, args struct {
	Email      string
	Categorias []string
}) (*interesseGQL, error) {
	dados, err := r.servico.RegistrarInteresse(ctx, args.Email, args.Categorias)
	if err != nil {
		return nil, falha(err)
	}
	return &interesseGQL{email: dados.Email, categorias: dados.Categorias}, nil
}

func (r *raiz) CancelarInteresse(ctx context.Context, args struct{ Email string }) (*interesseCanceladoGQL, error) {
	dados, err := r.servico.CancelarInteresse(ctx, args.Email)
	if err != nil {
		return nil, falha(err)
	}
	return &interesseCanceladoGQL{email: dados.Email}, nil
}

func (r *raiz) PedidoAtualizado(ctx context.Context, args struct{ ClienteID graphql.ID }) (<-chan *pedidoGQL, error) {
	clienteID, err := exigirClienteID(args.ClienteID)
	if err != nil {
		return nil, gql.NaSubscription(err)
	}

	mudancas, encerrar := r.notificacoes.pedidos.Assinar(clienteID)
	log.Printf("subscription pedidoAtualizado: cliente %s conectado (%d assinatura(s))",
		clienteID, r.notificacoes.pedidos.Conexoes(clienteID))
	return repassar(ctx, mudancas, func() {
		encerrar()
		log.Printf("subscription pedidoAtualizado: cliente %s desconectado", clienteID)
	}, novoPedidoGQL), nil
}

func (r *raiz) PromocaoGerada(ctx context.Context, args struct{ Email string }) (<-chan *promocaoGQL, error) {
	email, err := validarEmail(args.Email)
	if err != nil {
		return nil, gql.NaSubscription(falha(err))
	}

	promocoes, encerrar := r.notificacoes.promocoes.Assinar(email)
	log.Printf("subscription promocaoGerada: %s conectado (%d assinatura(s))",
		email, r.notificacoes.promocoes.Conexoes(email))
	return repassar(ctx, promocoes, func() {
		encerrar()
		log.Printf("subscription promocaoGerada: %s desconectado", email)
	}, func(p Promocao) *promocaoGQL { return &promocaoGQL{p} }), nil
}

// repassar converte cada notificação do hub para o tipo do resolver até o
// hub fechar o canal ou o cliente desconectar, e então encerra a assinatura.
func repassar[T, R any](ctx context.Context, entrada <-chan T, encerrar func(), f func(T) R) <-chan R {
	saida := make(chan R)
	go func() {
		defer close(saida)
		defer encerrar()
		for {
			select {
			case <-ctx.Done():
				return
			case valor, aberto := <-entrada:
				if !aberto {
					return
				}
				select {
				case saida <- f(valor):
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return saida
}

func exigirClienteID(id graphql.ID) (string, error) {
	clienteID := strings.TrimSpace(string(id))
	if clienteID == "" {
		return "", gql.Erro{Codigo: gql.CodigoEntradaInvalida, Mensagem: "informe clienteId"}
	}
	return clienteID, nil
}

func valorOuVazio(texto *string) string {
	if texto == nil {
		return ""
	}
	return *texto
}

func converter[T, R any](lista []T, f func(T) R) []R {
	convertida := make([]R, len(lista))
	for i, item := range lista {
		convertida[i] = f(item)
	}
	return convertida
}

// falha traduz os erros do serviço em erros GraphQL com código. Detalhes de
// falhas de infraestrutura vão para o log, não para o cliente.
func falha(err error) error {
	switch {
	case errors.Is(err, ErrPedidoInvalido), errors.Is(err, ErrInteresseInvalido):
		return gql.Erro{Codigo: gql.CodigoEntradaInvalida, Mensagem: err.Error()}
	case errors.Is(err, ErrPedidoNaoEncontrado):
		return gql.Erro{Codigo: gql.CodigoNaoEncontrado, Mensagem: ErrPedidoNaoEncontrado.Error()}
	case errors.Is(err, ErrPedidoEncerrado):
		return gql.Erro{Codigo: gql.CodigoConflito, Mensagem: ErrPedidoEncerrado.Error()}
	case errors.Is(err, ErrEstoqueIndisponivel):
		log.Printf("%v", err)
		return gql.Erro{Codigo: gql.CodigoIndisponivel, Mensagem: ErrEstoqueIndisponivel.Error()}
	case errors.Is(err, ErrBrokerIndisponivel):
		log.Printf("%v", err)
		return gql.Erro{Codigo: gql.CodigoIndisponivel, Mensagem: ErrBrokerIndisponivel.Error()}
	default:
		log.Printf("erro inesperado: %v", err)
		return gql.Erro{Codigo: gql.CodigoInterno, Mensagem: "erro inesperado"}
	}
}

// comCORS libera as origens do frontend: responde ao preflight (OPTIONS) que o
// navegador manda antes de um POST com JSON e marca as respostas com
// Access-Control-Allow-Origin.
func comCORS(origens []string, proximo http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origem := r.Header.Get("Origin"); slices.Contains(origens, origem) {
			w.Header().Set("Access-Control-Allow-Origin", origem)
			w.Header().Add("Vary", "Origin")
		}

		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "POST")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		proximo.ServeHTTP(w, r)
	})
}

type produtoGQL struct{ p Produto }

func (r *produtoGQL) ID() graphql.ID    { return graphql.ID(r.p.ID) }
func (r *produtoGQL) Nome() string      { return r.p.Nome }
func (r *produtoGQL) Categoria() string { return r.p.Categoria }
func (r *produtoGQL) Preco() float64    { return r.p.Preco }
func (r *produtoGQL) Quantidade() int32 { return int32(r.p.Quantidade) }

func (r *produtoGQL) PrecoOriginal() *float64 {
	if r.p.PrecoOriginal <= 0 {
		return nil
	}
	return &r.p.PrecoOriginal
}

type pedidoGQL struct{ p Pedido }

func novoPedidoGQL(p Pedido) *pedidoGQL { return &pedidoGQL{p} }

func (r *pedidoGQL) ID() graphql.ID          { return graphql.ID(r.p.ID) }
func (r *pedidoGQL) ClienteID() graphql.ID   { return graphql.ID(r.p.ClienteID) }
func (r *pedidoGQL) Cliente() string         { return r.p.Cliente }
func (r *pedidoGQL) Total() float64          { return r.p.Total }
func (r *pedidoGQL) Status() string          { return string(r.p.Status) }
func (r *pedidoGQL) Detalhe() string         { return r.p.Detalhe }
func (r *pedidoGQL) CriadoEm() graphql.Time  { return graphql.Time{Time: r.p.CriadoEm} }
func (r *pedidoGQL) Itens() []*itemPedidoGQL { return converter(r.p.Itens, novoItemPedidoGQL) }

func (r *pedidoGQL) Historico() []*marcaGQL {
	return converter(r.p.Historico, func(m Marca) *marcaGQL { return &marcaGQL{m} })
}

func (r *pedidoGQL) URLCheckout() *string {
	if r.p.URLCheckout == "" {
		return nil
	}
	return &r.p.URLCheckout
}

type itemPedidoGQL struct{ i evento.ItemPedido }

func novoItemPedidoGQL(i evento.ItemPedido) *itemPedidoGQL { return &itemPedidoGQL{i} }

func (r *itemPedidoGQL) ProdutoID() graphql.ID  { return graphql.ID(r.i.ProdutoID) }
func (r *itemPedidoGQL) Nome() string           { return r.i.Nome }
func (r *itemPedidoGQL) Quantidade() int32      { return int32(r.i.Quantidade) }
func (r *itemPedidoGQL) PrecoUnitario() float64 { return r.i.PrecoUnit }

type marcaGQL struct{ m Marca }

func (r *marcaGQL) Quando() graphql.Time { return graphql.Time{Time: r.m.Quando} }
func (r *marcaGQL) Status() string       { return string(r.m.Status) }
func (r *marcaGQL) Detalhe() string      { return r.m.Detalhe }

type interesseGQL struct {
	email      string
	categorias []string
}

func (r *interesseGQL) Email() string        { return r.email }
func (r *interesseGQL) Categorias() []string { return r.categorias }

type interesseCanceladoGQL struct{ email string }

func (r *interesseCanceladoGQL) Email() string { return r.email }

type promocaoGQL struct{ p Promocao }

func (r *promocaoGQL) ProdutoID() graphql.ID   { return graphql.ID(r.p.ProdutoID) }
func (r *promocaoGQL) Nome() string            { return r.p.Nome }
func (r *promocaoGQL) Categoria() string       { return r.p.Categoria }
func (r *promocaoGQL) PrecoDe() float64        { return r.p.PrecoDe }
func (r *promocaoGQL) PrecoPor() float64       { return r.p.PrecoPor }
func (r *promocaoGQL) Desconto() int32         { return int32(r.p.Desconto) }
func (r *promocaoGQL) ValidaAte() graphql.Time { return graphql.Time{Time: r.p.ValidaAte} }
