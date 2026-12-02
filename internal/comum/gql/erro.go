package gql

import (
	"errors"

	qerrors "github.com/graph-gophers/graphql-go/errors"
)

// Códigos de erro devolvidos em extensions.code, para o cliente distinguir o
// tipo de falha sem depender do texto da mensagem.
const (
	CodigoEntradaInvalida = "ENTRADA_INVALIDA"
	CodigoNaoEncontrado   = "NAO_ENCONTRADO"
	CodigoConflito        = "CONFLITO"
	CodigoIndisponivel    = "INDISPONIVEL"
	CodigoInterno         = "ERRO_INTERNO"
)

// Erro é o erro que um resolver devolve ao cliente: a mensagem vai em
// message e o código em extensions.code.
type Erro struct {
	Codigo   string
	Mensagem string
}

// Error devolve a mensagem.
func (e Erro) Error() string {
	return e.Mensagem
}

// Extensions coloca o código em extensions.code da resposta.
func (e Erro) Extensions() map[string]any {
	return map[string]any{"code": e.Codigo}
}

// NaSubscription prepara o erro de um resolver de subscription. A biblioteca
// só leva extensions para a resposta de uma subscription quando o resolver
// devolve *errors.QueryError; um Erro é convertido para esse tipo e os demais
// erros passam como estão.
func NaSubscription(err error) error {
	var e Erro
	if !errors.As(err, &e) {
		return err
	}
	return &qerrors.QueryError{Message: e.Mensagem, Extensions: e.Extensions(), ResolverError: e}
}
