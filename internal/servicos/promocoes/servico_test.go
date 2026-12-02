package promocoes

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"ecommerce/internal/comum/catalogo"
	"ecommerce/internal/comum/evento"
)

type publicado struct {
	chave string
	dados any
}

type publicadorFalso struct {
	publicados []publicado
	falhar     bool
}

func (p *publicadorFalso) PublicarECommerce(_ context.Context, chave string, dados any) error {
	if p.falhar {
		return errors.New("broker fora do ar")
	}
	p.publicados = append(p.publicados, publicado{chave: chave, dados: dados})
	return nil
}

func abrirBanco(t *testing.T, caminho string) *Repositorio {
	t.Helper()
	repositorio, err := AbrirRepositorio(caminho)
	if err != nil {
		t.Fatalf("abrindo banco de teste: %v", err)
	}
	t.Cleanup(func() { repositorio.Fechar() })
	return repositorio
}

func montar(t *testing.T) (*Servico, *Repositorio, *publicadorFalso) {
	t.Helper()
	repositorio := abrirBanco(t, filepath.Join(t.TempDir(), "promocoes.db"))
	publicador := &publicadorFalso{}
	return NovoServico(repositorio, publicador, time.Minute), repositorio, publicador
}

func promocaoPublicada(t *testing.T, publicador *publicadorFalso) evento.DadosPromocaoGerada {
	t.Helper()
	if len(publicador.publicados) != 1 || publicador.publicados[0].chave != evento.PromocaoGerada {
		t.Fatalf("esperava publicar %s, publicou %+v", evento.PromocaoGerada, publicador.publicados)
	}
	return publicador.publicados[0].dados.(evento.DadosPromocaoGerada)
}

func tratar(t *testing.T, s *Servico, tipo string, dados any) {
	t.Helper()
	env, err := evento.NovoEnvelope(tipo, evento.ServicoPrincipal, dados)
	if err != nil {
		t.Fatalf("montando %s: %v", tipo, err)
	}
	if err := s.Tratar(context.Background(), env); err != nil {
		t.Fatalf("tratando %s: %v", tipo, err)
	}
}

func inscrever(t *testing.T, s *Servico, email string, categorias ...string) {
	t.Helper()
	tratar(t, s, evento.InteressePromocao, evento.DadosInteressePromocao{Email: email, Categorias: categorias})
}

func exigirInscritos(t *testing.T, repositorio *Repositorio, categoria string, esperados ...string) {
	t.Helper()
	inscritos, err := repositorio.Inscritos(context.Background(), categoria)
	if err != nil {
		t.Fatalf("consultando inscritos: %v", err)
	}
	if !slices.Equal(inscritos, append([]string{}, esperados...)) {
		t.Fatalf("inscritos em %s: esperava %v, veio %v", categoria, esperados, inscritos)
	}
}

func TestInteresseNovoSubstituiAsCategorias(t *testing.T) {
	s, repositorio, _ := montar(t)

	inscrever(t, s, "ana@exemplo.com", "A", "B")
	inscrever(t, s, "ana@exemplo.com", "C")

	exigirInscritos(t, repositorio, "A")
	exigirInscritos(t, repositorio, "B")
	exigirInscritos(t, repositorio, "C", "ana@exemplo.com")
}

func TestCancelamentoRemoveTodasAsCategorias(t *testing.T) {
	s, repositorio, _ := montar(t)
	inscrever(t, s, "ana@exemplo.com", "A", "B")

	tratar(t, s, evento.InteresseCancelado, evento.DadosInteresseCancelado{Email: "ana@exemplo.com"})
	tratar(t, s, evento.InteresseCancelado, evento.DadosInteresseCancelado{Email: "nunca-inscrito@exemplo.com"})

	exigirInscritos(t, repositorio, "A")
	exigirInscritos(t, repositorio, "B")
}

func TestInteresseSemCategoriasEDescartado(t *testing.T) {
	s, _, _ := montar(t)

	env, err := evento.NovoEnvelope(evento.InteressePromocao, evento.ServicoPrincipal,
		evento.DadosInteressePromocao{Email: "ana@exemplo.com"})
	if err != nil {
		t.Fatalf("montando envelope: %v", err)
	}

	if err := s.Tratar(context.Background(), env); err == nil {
		t.Fatal("um interesse sem categorias deveria ser recusado")
	}
}

func TestInscricoesSobrevivemAReabrirOBanco(t *testing.T) {
	caminho := filepath.Join(t.TempDir(), "promocoes.db")

	primeiro, err := AbrirRepositorio(caminho)
	if err != nil {
		t.Fatalf("abrindo banco: %v", err)
	}
	inscrever(t, NovoServico(primeiro, &publicadorFalso{}, time.Minute), "ana@exemplo.com", "B")
	primeiro.Fechar()

	exigirInscritos(t, abrirBanco(t, caminho), "B", "ana@exemplo.com")
}

func TestPromocaoVaiSoParaOsInscritosDaCategoria(t *testing.T) {
	s, _, publicador := montar(t)
	inscrever(t, s, "ana@exemplo.com", "A")
	inscrever(t, s, "bruno@exemplo.com", "A", "C")

	if err := s.Promover(context.Background()); err != nil {
		t.Fatalf("promovendo: %v", err)
	}

	dados := promocaoPublicada(t, publicador)
	switch {
	case dados.Categoria == "A" && slices.Equal(dados.Destinatarios, []string{"ana@exemplo.com", "bruno@exemplo.com"}):
	case dados.Categoria == "C" && slices.Equal(dados.Destinatarios, []string{"bruno@exemplo.com"}):
	default:
		t.Fatalf("a promoção da categoria %s foi para %v", dados.Categoria, dados.Destinatarios)
	}
}

func TestSemInscritosNaoGeraPromocao(t *testing.T) {
	s, _, publicador := montar(t)

	if err := s.Promover(context.Background()); err != nil {
		t.Fatalf("promovendo: %v", err)
	}
	if len(publicador.publicados) != 0 {
		t.Fatalf("sem inscritos, nada deveria ser publicado, publicou %+v", publicador.publicados)
	}
}

func TestPromocaoPublicadaLevaOProdutoEOsPrecos(t *testing.T) {
	s, _, publicador := montar(t)
	inscrever(t, s, "ana@exemplo.com", "B")

	if err := s.Promover(context.Background()); err != nil {
		t.Fatalf("promovendo: %v", err)
	}

	dados := promocaoPublicada(t, publicador)
	produto, existe := catalogo.Buscar(dados.ProdutoID)
	switch {
	case !existe || produto.Categoria != "B" || dados.Categoria != "B":
		t.Fatalf("promoção de produto fora da categoria inscrita: %+v", dados)
	case dados.Nome != produto.Nome || dados.PrecoOriginal != produto.Preco:
		t.Fatalf("nome ou preço de tabela diferentes do catálogo: %+v", dados)
	case dados.PrecoPromocional <= 0 || dados.PrecoPromocional >= produto.Preco:
		t.Fatalf("preço promocional inesperado: %.2f (tabela %.2f)", dados.PrecoPromocional, produto.Preco)
	case !dados.ValidaAte.After(time.Now()):
		t.Fatalf("validade no passado: %v", dados.ValidaAte)
	case !slices.Equal(dados.Destinatarios, []string{"ana@exemplo.com"}):
		t.Fatalf("destinatários inesperados: %v", dados.Destinatarios)
	}
}

func TestFalhaAoPublicarAPromocaoDevolveErro(t *testing.T) {
	s, _, publicador := montar(t)
	publicador.falhar = true
	inscrever(t, s, "ana@exemplo.com", "B")

	if err := s.Promover(context.Background()); err == nil {
		t.Fatal("com o broker fora do ar, Promover deveria devolver erro")
	}
}

func TestGerarPromocaoAplicaODescontoNaCategoriaPedida(t *testing.T) {
	agora := time.Now()

	for i := 0; i < 50; i++ {
		promocao, gerada := gerarPromocao([]string{"C"}, agora)
		if !gerada {
			t.Fatal("a categoria C tem produtos, a promoção deveria ser gerada")
		}

		produto, _ := catalogo.Buscar(promocao.ProdutoID)
		semArredondar := produto.Preco * float64(100-promocao.Desconto) / 100
		centavos := promocao.PrecoPor * 100
		switch {
		case promocao.Categoria != "C":
			t.Fatalf("promoção fora da categoria pedida: %+v", promocao)
		case promocao.Desconto < DESCONTO_MIN || promocao.Desconto >= DESCONTO_MAX:
			t.Fatalf("desconto fora da faixa: %d", promocao.Desconto)
		case math.Abs(promocao.PrecoPor-semArredondar) > 0.005:
			t.Fatalf("preço com desconto errado: %.4f, esperava perto de %.4f", promocao.PrecoPor, semArredondar)
		case math.Abs(centavos-math.Round(centavos)) > 1e-6:
			t.Fatalf("preço promocional com mais de dois decimais: %v", promocao.PrecoPor)
		case !promocao.ValidaAte.After(agora):
			t.Fatalf("validade no passado: %v", promocao.ValidaAte)
		}
	}

	if _, gerada := gerarPromocao(nil, agora); gerada {
		t.Fatal("sem categorias, nenhuma promoção deveria ser gerada")
	}
}
