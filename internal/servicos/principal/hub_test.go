package principal

import "testing"

func pedidoDo(clienteID string) Pedido {
	return Pedido{ID: "PED-1", ClienteID: clienteID, Status: StatusAguardandoEstoque}
}

func TestHubEntregaSoParaAsAssinaturasDaChave(t *testing.T) {
	hub := NovoHub[Pedido]("pedidos")
	aba1, sair1 := hub.Assinar("cliente-1")
	defer sair1()
	aba2, sair2 := hub.Assinar("cliente-1")
	defer sair2()
	outro, sair3 := hub.Assinar("cliente-2")
	defer sair3()

	hub.Publicar("cliente-1", pedidoDo("cliente-1"))

	for nome, canal := range map[string]<-chan Pedido{"aba 1": aba1, "aba 2": aba2} {
		select {
		case pedido := <-canal:
			if pedido.ID != "PED-1" {
				t.Fatalf("a %s recebeu o pedido errado: %s", nome, pedido.ID)
			}
		default:
			t.Fatalf("a %s do dono não recebeu o pedido", nome)
		}
	}

	select {
	case pedido := <-outro:
		t.Fatalf("outro cliente recebeu o pedido %s", pedido.ID)
	default:
	}
}

func TestHubDerrubaAssinaturaQueNaoAcompanha(t *testing.T) {
	hub := NovoHub[Pedido]("pedidos")
	canal, sair := hub.Assinar("cliente-1")
	defer sair()

	for i := 0; i <= tamanhoFilaAssinatura; i++ {
		hub.Publicar("cliente-1", pedidoDo("cliente-1"))
	}

	recebidos := 0
	for range canal {
		recebidos++
	}

	if recebidos != tamanhoFilaAssinatura {
		t.Fatalf("esperava %d notificações antes da queda, vieram %d", tamanhoFilaAssinatura, recebidos)
	}
	if n := hub.Conexoes("cliente-1"); n != 0 {
		t.Fatalf("a assinatura lenta deveria ter saído do hub, restaram %d", n)
	}
}

func TestEncerrarAssinaturaFechaOCanalUmaVezSo(t *testing.T) {
	hub := NovoHub[Pedido]("pedidos")
	canal, sair := hub.Assinar("cliente-1")

	sair()
	sair()

	if _, aberto := <-canal; aberto {
		t.Fatal("o canal deveria estar fechado")
	}
	hub.Publicar("cliente-1", pedidoDo("cliente-1"))
}

func TestPromocaoChegaSoAosDestinatarios(t *testing.T) {
	notificacoes := NovasNotificacoes()
	ana, sairAna := notificacoes.promocoes.Assinar("ana@exemplo.com")
	defer sairAna()
	bruno, sairBruno := notificacoes.promocoes.Assinar("bruno@exemplo.com")
	defer sairBruno()

	notificacoes.PromocaoGerada(Promocao{ProdutoID: "P001", Categoria: "A"}, []string{"ana@exemplo.com"})

	select {
	case promocao := <-ana:
		if promocao.ProdutoID != "P001" {
			t.Fatalf("promoção errada: %+v", promocao)
		}
	default:
		t.Fatal("a inscrita na categoria não recebeu a promoção")
	}

	select {
	case promocao := <-bruno:
		t.Fatalf("quem não está entre os destinatários recebeu %+v", promocao)
	default:
	}
}
