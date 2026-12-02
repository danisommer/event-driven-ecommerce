package principal

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ecommerce/internal/comum/evento"
	"ecommerce/internal/comum/gql"
)

const origemTeste = "http://localhost:5173"

type respostaGraphQL struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message    string         `json:"message"`
		Extensions map[string]any `json:"extensions"`
	} `json:"errors"`
}

func (r respostaGraphQL) codigo() string {
	if len(r.Errors) == 0 {
		return ""
	}
	codigo, _ := r.Errors[0].Extensions["code"].(string)
	return codigo
}

func montarAPI(t *testing.T) (http.Handler, *Servico, *publicadorFalso) {
	t.Helper()
	pub := &publicadorFalso{}
	notificacoes := NovasNotificacoes()
	servico := NovoServico(NovoRegistro(), &estoqueFalso{}, pub, notificacoes)
	return NovoHandler(servico, notificacoes, []string{origemTeste}), servico, pub
}

func corpoGraphQL(query string, variaveis map[string]any) string {
	corpo, _ := json.Marshal(map[string]any{"query": query, "variables": variaveis})
	return string(corpo)
}

func executar(t *testing.T, handler http.Handler, query string, variaveis map[string]any) respostaGraphQL {
	t.Helper()
	resposta := httptest.NewRecorder()
	handler.ServeHTTP(resposta, httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(corpoGraphQL(query, variaveis))))

	if resposta.Code != http.StatusOK {
		t.Fatalf("esperava 200, veio %d: %s", resposta.Code, resposta.Body.String())
	}
	var lida respostaGraphQL
	if err := json.Unmarshal(resposta.Body.Bytes(), &lida); err != nil {
		t.Fatalf("resposta não é JSON válido: %v\n%s", err, resposta.Body.String())
	}
	return lida
}

const mutacaoCriarPedido = `mutation($clienteId: ID!, $itens: [ItemPedidoInput!]!) {
	criarPedido(clienteId: $clienteId, cliente: "Daniel", itens: $itens) { id clienteId status total itens { produtoId quantidade } }
}`

func TestCriarPedidoDevolveOPedidoEPublica(t *testing.T) {
	handler, _, pub := montarAPI(t)

	lida := executar(t, handler, mutacaoCriarPedido, map[string]any{
		"clienteId": "cliente-1",
		"itens":     []map[string]any{{"produtoId": "P001", "quantidade": 1}},
	})

	var data struct {
		CriarPedido struct {
			ID        string  `json:"id"`
			ClienteID string  `json:"clienteId"`
			Status    string  `json:"status"`
			Total     float64 `json:"total"`
		} `json:"criarPedido"`
	}
	if err := json.Unmarshal(lida.Data, &data); err != nil || len(lida.Errors) != 0 {
		t.Fatalf("resposta inesperada: %s %+v", lida.Data, lida.Errors)
	}
	pedido := data.CriarPedido
	if pedido.Status != string(StatusAguardandoEstoque) || pedido.Total != 4500 || pedido.ClienteID != "cliente-1" {
		t.Fatalf("pedido inesperado: %+v", pedido)
	}
	if len(pub.publicados) != 1 || pub.publicados[0].chave != evento.PedidoCriado {
		t.Fatalf("esperava publicar pedido.criado, publicou %v", pub.chaves())
	}
}

func TestProdutosVemDoEstoque(t *testing.T) {
	handler, _, _ := montarAPI(t)

	lida := executar(t, handler, `{ produtos { id preco precoOriginal quantidade } }`, nil)

	var data struct {
		Produtos []struct {
			ID string `json:"id"`
		} `json:"produtos"`
	}
	if err := json.Unmarshal(lida.Data, &data); err != nil || len(data.Produtos) == 0 {
		t.Fatalf("esperava a lista de produtos: %s %+v", lida.Data, lida.Errors)
	}
}

func TestErrosDaAPIVemComCodigo(t *testing.T) {
	handler, servico, _ := montarAPI(t)

	enviado, err := servico.CriarPedido(context.Background(), "cliente-1", "Daniel",
		[]ItemSolicitado{{ProdutoID: "P001", Quantidade: 1}})
	if err != nil {
		t.Fatalf("criando pedido: %v", err)
	}
	entregar(t, servico, evento.PedidoEnviado, evento.ServicoEntrega, evento.DadosPedidoEnviado{PedidoID: enviado.ID})

	cancelar := `mutation($id: ID!, $clienteId: ID!) { cancelarPedido(id: $id, clienteId: $clienteId) { id } }`
	interesse := `mutation($email: String!, $categorias: [String!]!) { registrarInteresse(email: $email, categorias: $categorias) { email } }`

	casos := []struct {
		nome      string
		query     string
		variaveis map[string]any
		codigo    string
	}{
		{"pedido com produto inexistente", mutacaoCriarPedido,
			map[string]any{"clienteId": "cliente-1", "itens": []map[string]any{{"produtoId": "P999", "quantidade": 1}}}, gql.CodigoEntradaInvalida},
		{"listar pedidos com clienteId vazio", `{ pedidos(clienteId: "") { id } }`, nil, gql.CodigoEntradaInvalida},
		{"cancelar pedido de outro cliente", cancelar, map[string]any{"id": enviado.ID, "clienteId": "cliente-2"}, gql.CodigoNaoEncontrado},
		{"cancelar pedido já enviado", cancelar, map[string]any{"id": enviado.ID, "clienteId": "cliente-1"}, gql.CodigoConflito},
		{"interesse com e-mail inválido", interesse, map[string]any{"email": "fulano", "categorias": []string{"A"}}, gql.CodigoEntradaInvalida},
		{"interesse válido", interesse, map[string]any{"email": "fulano@exemplo.com", "categorias": []string{"A"}}, ""},
		{"cancelar interesse", `mutation { cancelarInteresse(email: "fulano@exemplo.com") { email } }`, nil, ""},
	}

	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			lida := executar(t, handler, c.query, c.variaveis)
			if lida.codigo() != c.codigo {
				t.Fatalf("esperava o código %q, veio %q: %+v", c.codigo, lida.codigo(), lida.Errors)
			}
		})
	}
}

func TestCorpoQueNaoEJSONDa400(t *testing.T) {
	handler, _, _ := montarAPI(t)

	resposta := httptest.NewRecorder()
	handler.ServeHTTP(resposta, httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader("nada")))

	if resposta.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400, veio %d", resposta.Code)
	}
}

func TestCORSLiberaSoAOrigemDoFrontend(t *testing.T) {
	handler, _, _ := montarAPI(t)

	preflight := httptest.NewRequest(http.MethodOptions, "/graphql", nil)
	preflight.Header.Set("Origin", origemTeste)
	preflight.Header.Set("Access-Control-Request-Method", http.MethodPost)
	resposta := httptest.NewRecorder()
	handler.ServeHTTP(resposta, preflight)

	if resposta.Code != http.StatusNoContent || resposta.Header().Get("Access-Control-Allow-Origin") != origemTeste {
		t.Fatalf("preflight do frontend recusado: %d %v", resposta.Code, resposta.Header())
	}

	estranha := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(corpoGraphQL(`{ produtos { id } }`, nil)))
	estranha.Header.Set("Origin", "http://site-estranho.teste")
	resposta = httptest.NewRecorder()
	handler.ServeHTTP(resposta, estranha)

	if origem := resposta.Header().Get("Access-Control-Allow-Origin"); origem != "" {
		t.Fatalf("origem estranha não deveria ser liberada, veio %q", origem)
	}
}

// assinar abre uma subscription por graphql-sse e devolve o leitor do stream.
func assinar(t *testing.T, servidor *httptest.Server, query string, variaveis map[string]any) *bufio.Scanner {
	t.Helper()
	ctx, cancelar := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancelar)

	requisicao, err := http.NewRequestWithContext(ctx, http.MethodPost, servidor.URL+"/graphql", strings.NewReader(corpoGraphQL(query, variaveis)))
	if err != nil {
		t.Fatalf("montando requisição: %v", err)
	}
	requisicao.Header.Set("Content-Type", "application/json")
	requisicao.Header.Set("Accept", "text/event-stream")

	resposta, err := http.DefaultClient.Do(requisicao)
	if err != nil {
		t.Fatalf("abrindo a subscription: %v", err)
	}
	t.Cleanup(func() { resposta.Body.Close() })

	if tipo := resposta.Header.Get("Content-Type"); !strings.HasPrefix(tipo, "text/event-stream") {
		t.Fatalf("Content-Type inesperado: %q", tipo)
	}
	return bufio.NewScanner(resposta.Body)
}

// proximoNext lê o stream até o próximo evento next e devolve o data dele.
func proximoNext(t *testing.T, linhas *bufio.Scanner) respostaGraphQL {
	t.Helper()
	var nomeEvento string
	for linhas.Scan() {
		linha := linhas.Text()
		switch {
		case strings.HasPrefix(linha, "event: "):
			nomeEvento = strings.TrimPrefix(linha, "event: ")
		case strings.HasPrefix(linha, "data: ") && nomeEvento == "next":
			var lida respostaGraphQL
			if err := json.Unmarshal([]byte(strings.TrimPrefix(linha, "data: ")), &lida); err != nil {
				t.Fatalf("data do next não é um resultado GraphQL: %v", err)
			}
			return lida
		}
	}
	t.Fatalf("o stream acabou sem evento next (último evento: %q)", nomeEvento)
	return respostaGraphQL{}
}

func TestSubscriptionEntregaAMudancaDoPedidoAoDono(t *testing.T) {
	handler, servico, _ := montarAPI(t)
	servidor := httptest.NewServer(handler)
	t.Cleanup(servidor.Close)

	linhas := assinar(t, servidor, `subscription($clienteId: ID!) { pedidoAtualizado(clienteId: $clienteId) { id status } }`,
		map[string]any{"clienteId": "cliente-1"})

	criado, err := servico.CriarPedido(context.Background(), "cliente-1", "Daniel",
		[]ItemSolicitado{{ProdutoID: "P001", Quantidade: 1}})
	if err != nil {
		t.Fatalf("criando pedido: %v", err)
	}

	var data struct {
		PedidoAtualizado struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"pedidoAtualizado"`
	}
	lida := proximoNext(t, linhas)
	if err := json.Unmarshal(lida.Data, &data); err != nil {
		t.Fatalf("data inesperado: %s", lida.Data)
	}
	if data.PedidoAtualizado.ID != criado.ID || data.PedidoAtualizado.Status != string(StatusAguardandoEstoque) {
		t.Fatalf("pedido inesperado na subscription: %+v", data.PedidoAtualizado)
	}
}

func TestSubscriptionEntregaAPromocaoAoInscrito(t *testing.T) {
	handler, servico, _ := montarAPI(t)
	servidor := httptest.NewServer(handler)
	t.Cleanup(servidor.Close)

	linhas := assinar(t, servidor, `subscription($email: String!) { promocaoGerada(email: $email) { produtoId nome precoPor desconto } }`,
		map[string]any{"email": "Ana@Exemplo.com"})

	entregar(t, servico, evento.PromocaoGerada, evento.ServicoPromocoes, evento.DadosPromocaoGerada{
		ProdutoID:        "P002",
		Nome:             "Mouse sem fio",
		Categoria:        "A",
		PrecoOriginal:    150,
		PrecoPromocional: 120,
		Desconto:         20,
		ValidaAte:        time.Now().Add(time.Hour),
		Destinatarios:    []string{"ana@exemplo.com"},
	})

	var data struct {
		PromocaoGerada struct {
			ProdutoID string  `json:"produtoId"`
			PrecoPor  float64 `json:"precoPor"`
			Desconto  int     `json:"desconto"`
		} `json:"promocaoGerada"`
	}
	lida := proximoNext(t, linhas)
	if err := json.Unmarshal(lida.Data, &data); err != nil {
		t.Fatalf("data inesperado: %s", lida.Data)
	}
	if data.PromocaoGerada.ProdutoID != "P002" || data.PromocaoGerada.PrecoPor != 120 || data.PromocaoGerada.Desconto != 20 {
		t.Fatalf("promoção inesperada na subscription: %+v", data.PromocaoGerada)
	}
}

func TestSubscriptionComEmailInvalidoDevolveErroECompleta(t *testing.T) {
	handler, _, _ := montarAPI(t)
	servidor := httptest.NewServer(handler)
	t.Cleanup(servidor.Close)

	linhas := assinar(t, servidor, `subscription { promocaoGerada(email: "fulano") { produtoId } }`, nil)

	if lida := proximoNext(t, linhas); lida.codigo() != gql.CodigoEntradaInvalida {
		t.Fatalf("esperava erro %s, veio %+v", gql.CodigoEntradaInvalida, lida.Errors)
	}
	for linhas.Scan() {
		if linhas.Text() == "event: complete" {
			return
		}
	}
	t.Fatal("depois do erro, o stream deveria terminar com complete")
}
