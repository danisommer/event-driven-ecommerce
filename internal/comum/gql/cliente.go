package gql

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Cliente consulta a API GraphQL de outro serviço.
type Cliente struct {
	url     string
	cliente *http.Client
}

// NovoCliente aponta para o endpoint GraphQL em url.
func NovoCliente(url string, tempoLimite time.Duration) *Cliente {
	return &Cliente{url: url, cliente: &http.Client{Timeout: tempoLimite}}
}

type resposta struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// Consultar envia a operação por POST e decodifica o campo data em destino.
// Status fora de 200 e erros GraphQL na resposta viram erro.
func (c *Cliente) Consultar(ctx context.Context, query string, variaveis map[string]any, destino any) error {
	corpo, err := json.Marshal(Requisicao{Query: query, Variables: variaveis})
	if err != nil {
		return fmt.Errorf("serializando a consulta GraphQL: %w", err)
	}

	requisicao, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(corpo))
	if err != nil {
		return fmt.Errorf("montando requisição a %s: %w", c.url, err)
	}
	requisicao.Header.Set("Content-Type", "application/json")
	requisicao.Header.Set("Accept", "application/json")

	r, err := c.cliente.Do(requisicao)
	if err != nil {
		return fmt.Errorf("chamando %s: %w", c.url, err)
	}
	defer r.Body.Close()

	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("%s respondeu %d", c.url, r.StatusCode)
	}

	var lida resposta
	if err := json.NewDecoder(r.Body).Decode(&lida); err != nil {
		return fmt.Errorf("lendo resposta de %s: %w", c.url, err)
	}
	if len(lida.Errors) > 0 {
		mensagens := make([]string, 0, len(lida.Errors))
		for _, e := range lida.Errors {
			mensagens = append(mensagens, e.Message)
		}
		return fmt.Errorf("%s respondeu com erro: %s", c.url, strings.Join(mensagens, "; "))
	}
	if len(lida.Data) == 0 {
		return errors.New(c.url + " respondeu sem data")
	}
	if err := json.Unmarshal(lida.Data, destino); err != nil {
		return fmt.Errorf("decodificando data de %s: %w", c.url, err)
	}
	return nil
}
