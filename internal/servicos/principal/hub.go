package principal

import (
	"log"
	"sync"
)

// tamanhoFilaAssinatura é quantas notificações uma assinatura pode ter
// pendentes antes de ser considerada lenta demais.
const tamanhoFilaAssinatura = 16

// Hub entrega cada notificação às assinaturas abertas para uma chave. Uma
// chave pode ter várias assinaturas, uma por aba.
type Hub[T any] struct {
	nome     string
	mu       sync.Mutex
	conexoes map[string]map[chan T]struct{}
}

// NovoHub cria um hub sem assinaturas. nome só aparece no log.
func NovoHub[T any](nome string) *Hub[T] {
	return &Hub[T]{nome: nome, conexoes: make(map[string]map[chan T]struct{})}
}

// Assinar abre uma assinatura para a chave. Devolve o canal das notificações
// e a função que encerra a assinatura. O canal é fechado quando a assinatura
// acaba ou quando ela fica para trás.
func (h *Hub[T]) Assinar(chave string) (<-chan T, func()) {
	canal := make(chan T, tamanhoFilaAssinatura)

	h.mu.Lock()
	if h.conexoes[chave] == nil {
		h.conexoes[chave] = make(map[chan T]struct{})
	}
	h.conexoes[chave][canal] = struct{}{}
	h.mu.Unlock()

	return canal, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.remover(chave, canal)
	}
}

// Publicar entrega o valor a todas as assinaturas da chave, sem esperar. Uma
// assinatura com a fila cheia é derrubada: o cliente reassina e busca o
// estado atual, em vez de o consumidor do RabbitMQ ficar travado esperando.
func (h *Hub[T]) Publicar(chave string, valor T) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for canal := range h.conexoes[chave] {
		select {
		case canal <- valor:
		default:
			log.Printf("subscription de %s: uma assinatura de %s não acompanhou e foi derrubada", h.nome, chave)
			h.remover(chave, canal)
		}
	}
}

// Conexoes diz quantas assinaturas a chave tem abertas.
func (h *Hub[T]) Conexoes(chave string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.conexoes[chave])
}

// remover tira a assinatura do hub e fecha o canal, uma vez só. Quem chama
// segura h.mu.
func (h *Hub[T]) remover(chave string, canal chan T) {
	conexoes := h.conexoes[chave]
	if _, aberta := conexoes[canal]; !aberta {
		return
	}

	delete(conexoes, canal)
	close(canal)
	if len(conexoes) == 0 {
		delete(h.conexoes, chave)
	}
}

// Notificacoes guarda as assinaturas das GraphQL Subscriptions: mudanças de
// pedido por cliente e promoções por e-mail inscrito.
type Notificacoes struct {
	pedidos   *Hub[Pedido]
	promocoes *Hub[Promocao]
}

// NovasNotificacoes cria os hubs de pedidos e de promoções.
func NovasNotificacoes() *Notificacoes {
	return &Notificacoes{pedidos: NovoHub[Pedido]("pedidos"), promocoes: NovoHub[Promocao]("promoções")}
}

// PedidoMudou entrega o pedido às assinaturas do dono dele.
func (n *Notificacoes) PedidoMudou(pedido Pedido) {
	n.pedidos.Publicar(pedido.ClienteID, pedido)
}

// PromocaoGerada entrega a promoção às assinaturas de cada e-mail inscrito.
func (n *Notificacoes) PromocaoGerada(promocao Promocao, destinatarios []string) {
	for _, email := range destinatarios {
		n.promocoes.Publicar(email, promocao)
	}
}
