// Package gql reúne o que os microsserviços com API GraphQL fazem igual:
// atender o endpoint /graphql, responder consultas e mutações em JSON,
// transmitir subscriptions pelo protocolo graphql-sse e consultar outro
// serviço como cliente GraphQL.
package gql

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/graph-gophers/graphql-go"
	qerrors "github.com/graph-gophers/graphql-go/errors"

	"ecommerce/internal/comum/rest"
)

// intervaloBatida é de quanto em quanto tempo um stream recebe um comentário,
// para não ser derrubado por inatividade.
const intervaloBatida = 15 * time.Second

// Requisicao é o corpo de uma operação GraphQL enviada por POST.
type Requisicao struct {
	Query         string         `json:"query"`
	OperationName string         `json:"operationName,omitempty"`
	Variables     map[string]any `json:"variables,omitempty"`
}

// NovoHandler atende POST /graphql com o schema. Com Accept: text/event-stream
// a operação é transmitida pelo protocolo graphql-sse no modo de conexões
// distintas: um evento next por resultado e um complete no fim. É assim que
// as subscriptions chegam ao cliente. Sem esse cabeçalho, a resposta é um
// único JSON.
func NovoHandler(schema *graphql.Schema) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var requisicao Requisicao
		if err := json.NewDecoder(r.Body).Decode(&requisicao); err != nil || requisicao.Query == "" {
			rest.ResponderJSON(w, http.StatusBadRequest, &graphql.Response{
				Errors: []*qerrors.QueryError{qerrors.Errorf("o corpo deve ser JSON com query, e opcionalmente variables e operationName")},
			})
			return
		}

		switch {
		case aceitaStream(r):
			transmitir(w, r, schema, requisicao)
		default:
			resposta := schema.Exec(r.Context(), requisicao.Query, requisicao.OperationName, requisicao.Variables)
			rest.ResponderJSON(w, http.StatusOK, resposta)
		}
	})
}

func aceitaStream(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/event-stream")
}

// transmitir executa a operação como stream e escreve cada resultado como um
// evento next. Termina com complete quando a operação acaba, ou em silêncio
// quando o cliente desconecta.
func transmitir(w http.ResponseWriter, r *http.Request, schema *graphql.Schema, requisicao Requisicao) {
	resultados, err := schema.Subscribe(r.Context(), requisicao.Query, requisicao.OperationName, requisicao.Variables)
	if err != nil {
		log.Printf("graphql-sse: %v", err)
		rest.ResponderJSON(w, http.StatusBadRequest, &graphql.Response{Errors: []*qerrors.QueryError{qerrors.Errorf("%v", err)}})
		return
	}

	controle := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if err := controle.Flush(); err != nil {
		log.Printf("graphql-sse: a conexão não aceita streaming: %v", err)
		return
	}

	batida := time.NewTicker(intervaloBatida)
	defer batida.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case resultado, aberto := <-resultados:
			if !aberto {
				escrever(w, controle, "event: complete\ndata:\n\n")
				return
			}
			dados, err := json.Marshal(resultado)
			if err != nil {
				log.Printf("graphql-sse: serializando resultado: %v", err)
				return
			}
			if err := escrever(w, controle, fmt.Sprintf("event: next\ndata: %s\n\n", dados)); err != nil {
				return
			}
		case <-batida.C:
			if err := escrever(w, controle, ":\n\n"); err != nil {
				return
			}
		}
	}
}

func escrever(w http.ResponseWriter, controle *http.ResponseController, texto string) error {
	if _, err := fmt.Fprint(w, texto); err != nil {
		return err
	}
	return controle.Flush()
}
