package estoque

import (
	"context"
	"log"
	"net/http"

	"github.com/graph-gophers/graphql-go"

	"ecommerce/internal/comum/gql"
)

const esquemaGraphQL = `
schema {
	query: Query
}

type Query {
	"Produtos com saldo, já com o preço promocional quando houver."
	produtosDisponiveis: [Produto!]!
	"Produto com qualquer saldo; nulo quando não existe."
	produto(id: ID!): Produto
}

type Produto {
	id: ID!
	nome: String!
	categoria: String!
	"Preço que vale agora."
	preco: Float!
	"Preço de tabela; só vem quando há promoção."
	precoOriginal: Float
	quantidade: Int!
}
`

var errConsulta = gql.Erro{Codigo: gql.CodigoInterno, Mensagem: "não consegui consultar o estoque"}

// Consulta é o que a API GraphQL precisa do serviço para responder.
type Consulta interface {
	ProdutosDisponiveis(ctx context.Context) ([]Produto, error)
	Produto(ctx context.Context, id string) (Produto, bool, error)
}

// NovoHandler monta o endpoint POST /graphql do Estoque, consumido pelo
// Gateway, com as queries produtosDisponiveis e produto(id).
func NovoHandler(consulta Consulta) http.Handler {
	schema := graphql.MustParseSchema(esquemaGraphQL, &raiz{consulta: consulta}, graphql.UseStringDescriptions())

	mux := http.NewServeMux()
	mux.Handle("POST /graphql", gql.NovoHandler(schema))
	return mux
}

type raiz struct {
	consulta Consulta
}

func (r *raiz) ProdutosDisponiveis(ctx context.Context) ([]*produtoGQL, error) {
	produtos, err := r.consulta.ProdutosDisponiveis(ctx)
	if err != nil {
		log.Printf("produtosDisponiveis: %v", err)
		return nil, errConsulta
	}

	log.Printf("produtosDisponiveis: %d produto(s) com saldo", len(produtos))
	lista := make([]*produtoGQL, len(produtos))
	for i, p := range produtos {
		lista[i] = &produtoGQL{p}
	}
	return lista, nil
}

func (r *raiz) Produto(ctx context.Context, args struct{ ID graphql.ID }) (*produtoGQL, error) {
	id := string(args.ID)
	produto, existe, err := r.consulta.Produto(ctx, id)

	switch {
	case err != nil:
		log.Printf("produto(%s): %v", id, err)
		return nil, errConsulta
	case !existe:
		log.Printf("produto(%s): não existe", id)
		return nil, nil
	default:
		log.Printf("produto(%s): saldo %d", id, produto.Quantidade)
		return &produtoGQL{produto}, nil
	}
}

type produtoGQL struct {
	p Produto
}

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
