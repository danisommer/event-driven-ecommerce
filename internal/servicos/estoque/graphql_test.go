package estoque

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ecommerce/internal/comum/catalogo"
)

const camposProduto = `id nome categoria preco precoOriginal quantidade`

type produtoLido struct {
	ID            string   `json:"id"`
	Nome          string   `json:"nome"`
	Categoria     string   `json:"categoria"`
	Preco         float64  `json:"preco"`
	PrecoOriginal *float64 `json:"precoOriginal"`
	Quantidade    int      `json:"quantidade"`
}

type respostaLida struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message    string         `json:"message"`
		Extensions map[string]any `json:"extensions"`
	} `json:"errors"`
}

func consultar(t *testing.T, s *Servico, query string, variaveis map[string]any, destino any) respostaLida {
	t.Helper()
	corpo, _ := json.Marshal(map[string]any{"query": query, "variables": variaveis})
	resposta := httptest.NewRecorder()
	NovoHandler(s).ServeHTTP(resposta, httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(string(corpo))))

	if resposta.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d: %s", resposta.Code, resposta.Body.String())
	}
	var lida respostaLida
	if err := json.Unmarshal(resposta.Body.Bytes(), &lida); err != nil {
		t.Fatalf("resposta não é JSON válido: %v\n%s", err, resposta.Body.String())
	}
	if destino != nil && len(lida.Data) > 0 {
		if err := json.Unmarshal(lida.Data, destino); err != nil {
			t.Fatalf("data inesperado: %v\n%s", err, lida.Data)
		}
	}
	return lida
}

func TestProdutosDisponiveisListaSoQuemTemSaldo(t *testing.T) {
	s, _ := montar(t)
	tratar(t, s, pedidoCriado(t, "PED-20", item("P006", 8)))

	var data struct {
		ProdutosDisponiveis []produtoLido `json:"produtosDisponiveis"`
	}
	consultar(t, s, `{ produtosDisponiveis { `+camposProduto+` } }`, nil, &data)

	if len(data.ProdutosDisponiveis) != len(catalogo.Produtos)-1 {
		t.Fatalf("esperava %d produtos, vieram %d", len(catalogo.Produtos)-1, len(data.ProdutosDisponiveis))
	}
	for _, p := range data.ProdutosDisponiveis {
		if p.ID == "P006" {
			t.Fatal("o P006 está sem saldo e não deveria aparecer na lista")
		}
	}
}

func TestProdutoDevolveMesmoSemSaldo(t *testing.T) {
	s, _ := montar(t)
	tratar(t, s, pedidoCriado(t, "PED-21", item("P006", 8)))

	var data struct {
		Produto *produtoLido `json:"produto"`
	}
	consultar(t, s, `query($id: ID!) { produto(id: $id) { `+camposProduto+` } }`, map[string]any{"id": "P006"}, &data)

	p := data.Produto
	if p == nil || p.ID != "P006" || p.Quantidade != 0 || p.Preco != 450 || p.PrecoOriginal != nil {
		t.Fatalf("produto inesperado: %+v", p)
	}
}

func TestProdutosDisponiveisMostraOPrecoPromocional(t *testing.T) {
	s, _ := montar(t)
	tratar(t, s, promocaoGerada(t, "P005", 167.2, time.Now().Add(time.Hour)))

	var data struct {
		ProdutosDisponiveis []produtoLido `json:"produtosDisponiveis"`
	}
	consultar(t, s, `{ produtosDisponiveis { `+camposProduto+` } }`, nil, &data)

	for _, p := range data.ProdutosDisponiveis {
		if p.ID == "P005" {
			if p.Preco != 167.2 || p.PrecoOriginal == nil || *p.PrecoOriginal != 190 {
				t.Fatalf("P005 deveria sair com o preço promocional: %+v", p)
			}
			return
		}
	}
	t.Fatal("P005 não apareceu na lista")
}

func TestProdutoInexistenteVemNulo(t *testing.T) {
	s, _ := montar(t)

	var data struct {
		Produto *produtoLido `json:"produto"`
	}
	lida := consultar(t, s, `query($id: ID!) { produto(id: $id) { id } }`, map[string]any{"id": "P999"}, &data)

	if len(lida.Errors) != 0 || data.Produto != nil {
		t.Fatalf("produto inexistente deveria vir nulo e sem erro: %+v %s", lida.Errors, lida.Data)
	}
}

func TestConsultaInvalidaDevolveErroGraphQL(t *testing.T) {
	s, _ := montar(t)

	lida := consultar(t, s, `{ produtosDisponiveis { campoQueNaoExiste } }`, nil, nil)

	if len(lida.Errors) == 0 {
		t.Fatal("um campo inexistente deveria gerar erro de validação")
	}
}
