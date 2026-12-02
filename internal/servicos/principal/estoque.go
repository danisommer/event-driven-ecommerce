package principal

import (
	"context"
	"strings"
	"time"

	"ecommerce/internal/comum/gql"
)

const tempoLimiteEstoque = 3 * time.Second

const (
	consultaDisponiveis = `query ProdutosDisponiveis {
	produtosDisponiveis { id nome categoria preco precoOriginal quantidade }
}`
	consultaProduto = `query Produto($id: ID!) {
	produto(id: $id) { id nome categoria preco precoOriginal quantidade }
}`
)

// Produto é um produto como o MS Estoque o descreve. Preco já é o que vale
// agora; PrecoOriginal só vem preenchido quando há promoção.
type Produto struct {
	ID            string  `json:"id"`
	Nome          string  `json:"nome"`
	Categoria     string  `json:"categoria"`
	Preco         float64 `json:"preco"`
	PrecoOriginal float64 `json:"precoOriginal"`
	Quantidade    int     `json:"quantidade"`
}

// ClienteEstoque consulta o MS Estoque pela API GraphQL dele.
type ClienteEstoque struct {
	cliente *gql.Cliente
}

// NovoClienteEstoque aponta para o MS Estoque em urlBase, no endpoint
// /graphql.
func NovoClienteEstoque(urlBase string) *ClienteEstoque {
	return &ClienteEstoque{cliente: gql.NovoCliente(strings.TrimRight(urlBase, "/")+"/graphql", tempoLimiteEstoque)}
}

// Disponiveis lista os produtos com saldo, pela query produtosDisponiveis.
func (c *ClienteEstoque) Disponiveis(ctx context.Context) ([]Produto, error) {
	var data struct {
		ProdutosDisponiveis []Produto `json:"produtosDisponiveis"`
	}
	if err := c.cliente.Consultar(ctx, consultaDisponiveis, nil, &data); err != nil {
		return nil, err
	}
	return data.ProdutosDisponiveis, nil
}

// Produto busca um produto com qualquer saldo, pela query produto(id). O
// segundo retorno é falso quando o Estoque responde nulo.
func (c *ClienteEstoque) Produto(ctx context.Context, id string) (Produto, bool, error) {
	var data struct {
		Produto *Produto `json:"produto"`
	}
	if err := c.cliente.Consultar(ctx, consultaProduto, map[string]any{"id": id}, &data); err != nil {
		return Produto{}, false, err
	}
	if data.Produto == nil {
		return Produto{}, false, nil
	}
	return *data.Produto, true, nil
}
