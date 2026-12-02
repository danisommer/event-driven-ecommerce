"use strict";

const API = `${location.protocol}//${location.hostname}:8080/graphql`;

const ESPERA_RECONEXAO = 3000;

const CAMPOS_PRODUTO = "id nome categoria preco precoOriginal quantidade";
const CAMPOS_PEDIDO = `id clienteId cliente status detalhe total urlCheckout criadoEm
  itens { produtoId nome quantidade precoUnitario }
  historico { quando status detalhe }`;
const CAMPOS_PROMOCAO = "produtoId nome categoria precoDe precoPor desconto validaAte";

const CATEGORIAS = [
  { codigo: "A", nome: "Informática" },
  { codigo: "B", nome: "Casa e cozinha" },
  { codigo: "C", nome: "Moda e esporte" },
];

const ROTULOS_STATUS = {
  aguardando_estoque: "Aguardando estoque",
  estoque_confirmado: "Estoque confirmado",
  aguardando_pagamento: "Aguardando pagamento",
  pagamento_aprovado: "Pagamento aprovado",
  enviado: "Pedido enviado",
  sem_estoque: "Sem estoque",
  pagamento_recusado: "Pagamento recusado",
  cancelado: "Cancelado",
};

const TOM_STATUS = {
  aguardando_estoque: "andamento",
  estoque_confirmado: "andamento",
  aguardando_pagamento: "atencao",
  pagamento_aprovado: "sucesso",
  enviado: "sucesso",
  sem_estoque: "erro",
  pagamento_recusado: "erro",
  cancelado: "erro",
};

const ENCERRADOS = new Set(["enviado", "sem_estoque", "pagamento_recusado", "cancelado"]);

const moeda = new Intl.NumberFormat("pt-BR", { style: "currency", currency: "BRL" });
const horario = new Intl.DateTimeFormat("pt-BR", { dateStyle: "short", timeStyle: "medium" });

const estado = {
  clienteId: lerOuCriarClienteId(),
  produtos: [],
  filtro: "",
  carrinho: new Map(),
  enviando: false,
  pedidos: new Map(),
  historicosAbertos: new Set(),
  abasDePagamento: new Map(),
  promocoes: [],
  pararPromocoes: null,
};

const $ = (id) => document.getElementById(id);

/** Cria um elemento com atributos (on* viram ouvintes de evento) e filhos. */
function el(tag, atributos = {}, ...filhos) {
  const elemento = document.createElement(tag);
  for (const [nome, valor] of Object.entries(atributos)) {
    if (nome.startsWith("on")) {
      elemento.addEventListener(nome.slice(2), valor);
    } else if (valor === true) {
      elemento.setAttribute(nome, "");
    } else if (valor !== false && valor != null) {
      elemento.setAttribute(nome, valor);
    }
  }
  elemento.append(...filhos.filter((filho) => filho != null && filho !== false));
  return elemento;
}

function lerArmazenado(chave) {
  try {
    return localStorage.getItem(chave);
  } catch {
    return null;
  }
}

function guardar(chave, valor) {
  try {
    localStorage.setItem(chave, valor);
  } catch {}
}

/** Devolve o identificador deste navegador, criando um na primeira visita. */
function lerOuCriarClienteId() {
  const salvo = lerArmazenado("loja.clienteId");
  if (salvo) return salvo;

  const novo = typeof crypto.randomUUID === "function"
    ? crypto.randomUUID()
    : `cli-${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
  guardar("loja.clienteId", novo);
  return novo;
}

/** Envia uma operação ao endpoint GraphQL do Gateway e devolve o data; um erro GraphQL vira exceção com a mensagem da loja. */
async function graphql(query, variables = {}) {
  let resposta;
  try {
    resposta = await fetch(API, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ query, variables }),
    });
  } catch {
    throw new Error("Não consegui falar com a loja. O Gateway está no ar?");
  }

  const corpo = await resposta.json().catch(() => null);
  if (corpo?.errors?.length) {
    throw new Error(corpo.errors[0].message);
  }
  if (!resposta.ok || !corpo?.data) {
    throw new Error(`A loja respondeu ${resposta.status}.`);
  }
  return corpo.data;
}

/** Lê um stream text/event-stream e chama aoEvento(nome, dados) a cada evento; comentários de batida são ignorados. */
async function lerEventos(corpo, aoEvento) {
  const leitor = corpo.pipeThrough(new TextDecoderStream()).getReader();
  let pendente = "";

  for (;;) {
    const { value, done } = await leitor.read();
    if (done) return;
    pendente += value;

    let fim;
    while ((fim = pendente.indexOf("\n\n")) >= 0) {
      const bloco = pendente.slice(0, fim);
      pendente = pendente.slice(fim + 2);

      let nome = null;
      const dados = [];
      for (const linha of bloco.split("\n")) {
        if (linha.startsWith("event:")) nome = linha.slice(6).trim();
        if (linha.startsWith("data:")) dados.push(linha.slice(5).replace(/^ /, ""));
      }
      if (nome) aoEvento(nome, dados.join("\n"));
    }
  }
}

/**
 * Abre uma GraphQL Subscription pelo protocolo graphql-sse, no modo de
 * conexões distintas: um POST com Accept: text/event-stream que fica aberto
 * recebendo um evento next por resultado, até o complete. Se o stream cai,
 * reabre depois de ESPERA_RECONEXAO; se o Gateway recusa a operação, para e
 * chama aoErro. Devolve a função que encerra a subscription.
 */
function assinar(query, variables, { aoConectar, aoReceber, aoCair, aoErro }) {
  let ativa = true;
  let controle = null;

  async function abrir() {
    controle = new AbortController();
    let recusa = null;

    try {
      const resposta = await fetch(API, {
        method: "POST",
        headers: { "Content-Type": "application/json", Accept: "text/event-stream" },
        body: JSON.stringify({ query, variables }),
        signal: controle.signal,
      });
      if (!resposta.ok || !resposta.body) throw new Error(`A loja respondeu ${resposta.status}.`);

      aoConectar?.();
      await lerEventos(resposta.body, (nome, dados) => {
        if (nome !== "next") return;
        const resultado = JSON.parse(dados);
        if (resultado.errors?.length) {
          recusa = resultado.errors[0].message;
        } else {
          aoReceber(resultado.data);
        }
      });
    } catch {}

    if (!ativa) return;
    if (recusa) {
      ativa = false;
      aoErro?.(recusa);
      return;
    }
    aoCair?.();
    setTimeout(() => ativa && abrir(), ESPERA_RECONEXAO);
  }

  abrir();
  return () => {
    ativa = false;
    controle?.abort();
  };
}

function avisar(texto, tom = "andamento") {
  const aviso = el("div", { class: `aviso ${tom}`, role: "status" }, texto);
  $("avisos").append(aviso);
  setTimeout(() => aviso.remove(), 6000);
}

function marcarConexao(situacao) {
  const textos = { conectado: "Tempo real conectado", reconectando: "Reconectando…" };
  $("conexao").dataset.estado = situacao;
  $("conexao-texto").textContent = textos[situacao];
}

async function carregarProdutos() {
  try {
    estado.produtos = (await graphql(`query { produtos { ${CAMPOS_PRODUTO} } }`)).produtos;
  } catch (erro) {
    $("produtos").replaceChildren(el("p", { class: "vazio" }, erro.message));
    return;
  }

  for (const [id, linha] of estado.carrinho) {
    const atual = estado.produtos.find((produto) => produto.id === id);
    if (atual) estado.carrinho.set(id, { ...linha, produto: atual });
  }
  desenharCatalogo();
  desenharCarrinho();
}

function desenharFiltros() {
  const opcoes = [{ codigo: "", nome: "Todas" }, ...CATEGORIAS];
  $("filtros").replaceChildren(...opcoes.map((categoria) =>
    el("button", {
      type: "button",
      class: "filtro",
      "aria-pressed": String(estado.filtro === categoria.codigo),
      onclick: () => {
        estado.filtro = categoria.codigo;
        desenharFiltros();
        desenharCatalogo();
      },
    }, categoria.codigo ? `${categoria.codigo} · ${categoria.nome}` : categoria.nome)));
}

function desenharCatalogo() {
  const visiveis = estado.produtos.filter((produto) => !estado.filtro || produto.categoria === estado.filtro);
  if (visiveis.length === 0) {
    $("produtos").replaceChildren(el("p", { class: "vazio" }, "Nenhum produto com estoque nesta categoria."));
    return;
  }
  $("produtos").replaceChildren(...visiveis.map(cartaoDeProduto));
}

function cartaoDeProduto(produto) {
  const emPromocao = produto.precoOriginal > produto.preco;
  const desconto = emPromocao ? Math.round((1 - produto.preco / produto.precoOriginal) * 100) : 0;

  return el("article", { class: emPromocao ? "produto em-promocao" : "produto" },
    el("span", { class: "etiqueta" }, `Categoria ${produto.categoria}`),
    emPromocao && el("span", { class: "selo-promocao" }, `Promoção −${desconto}%`),
    el("h3", {}, produto.nome),
    el("p", { class: "preco" },
      emPromocao && el("s", { class: "preco-antigo" }, moeda.format(produto.precoOriginal)),
      moeda.format(produto.preco)),
    el("p", { class: "estoque" }, `${produto.quantidade} em estoque`),
    el("button", { type: "button", class: "botao", onclick: () => adicionar(produto) }, "Adicionar ao carrinho"));
}

function adicionar(produto) {
  const linha = estado.carrinho.get(produto.id);
  estado.carrinho.set(produto.id, { produto, quantidade: (linha?.quantidade ?? 0) + 1 });
  desenharCarrinho();
  avisar(`${produto.nome} no carrinho.`, "sucesso");
}

function alterarQuantidade(produtoId, delta) {
  const linha = estado.carrinho.get(produtoId);
  if (!linha) return;

  const quantidade = linha.quantidade + delta;
  if (quantidade <= 0) {
    estado.carrinho.delete(produtoId);
  } else {
    estado.carrinho.set(produtoId, { ...linha, quantidade });
  }
  desenharCarrinho();
}

function desenharCarrinho() {
  const linhas = [...estado.carrinho.values()];
  const total = linhas.reduce((soma, linha) => soma + linha.produto.preco * linha.quantidade, 0);

  $("itens-carrinho").replaceChildren(...(linhas.length === 0
    ? [el("li", { class: "vazio" }, "Seu carrinho está vazio.")]
    : linhas.map(linhaDoCarrinho)));
  $("total-carrinho").textContent = moeda.format(total);
  $("finalizar").disabled = linhas.length === 0 || estado.enviando;
  $("finalizar").textContent = estado.enviando ? "Enviando…" : "Finalizar pedido";
}

function linhaDoCarrinho({ produto, quantidade }) {
  const acimaDoEstoque = quantidade > produto.quantidade;
  return el("li", { class: "linha-carrinho" },
    el("div", {},
      el("strong", {}, produto.nome),
      el("span", { class: "subtotal" }, moeda.format(produto.preco * quantidade)),
      acimaDoEstoque && el("span", { class: "alerta" },
        `Acima das ${produto.quantidade} unidades em estoque: quem decide é o Estoque.`)),
    el("div", { class: "quantidade" },
      el("button", {
        type: "button",
        class: "mini",
        "aria-label": `Tirar uma unidade de ${produto.nome}`,
        onclick: () => alterarQuantidade(produto.id, -1),
      }, "−"),
      el("span", {}, String(quantidade)),
      el("button", {
        type: "button",
        class: "mini",
        "aria-label": `Pôr mais uma unidade de ${produto.nome}`,
        onclick: () => alterarQuantidade(produto.id, 1),
      }, "+")));
}

/**
 * Abre a aba do pagamento ainda dentro do clique, que é quando o navegador
 * permite abrir janelas; ela recebe a URL do Mock quando a subscription trouxer.
 */
function abrirAbaDePagamento() {
  const aba = window.open("", "_blank");
  if (!aba) return null;

  aba.document.title = "Pagamento";
  aba.document.body.innerHTML =
    '<p style="font-family:system-ui;padding:24px">Aguardando a loja gerar o link de pagamento…</p>';
  return aba;
}

async function finalizarPedido() {
  if (estado.carrinho.size === 0 || estado.enviando) return;

  const aba = abrirAbaDePagamento();
  estado.enviando = true;
  desenharCarrinho();

  try {
    const { criarPedido: pedido } = await graphql(
      `mutation CriarPedido($clienteId: ID!, $cliente: String, $itens: [ItemPedidoInput!]!) {
        criarPedido(clienteId: $clienteId, cliente: $cliente, itens: $itens) { ${CAMPOS_PEDIDO} }
      }`,
      {
        clienteId: estado.clienteId,
        cliente: $("nome-cliente").value.trim(),
        itens: [...estado.carrinho.values()].map(({ produto, quantidade }) => ({ produtoId: produto.id, quantidade })),
      });

    if (aba) {
      estado.abasDePagamento.set(pedido.id, aba);
    } else {
      avisar("O navegador bloqueou a nova aba. Use o botão “Ir para o pagamento” no pedido.", "atencao");
    }
    estado.carrinho.clear();
    atualizarPedido(pedido, false);
    avisar(`Pedido ${pedido.id} recebido. O status muda sozinho em “Meus pedidos”.`);
  } catch (erro) {
    aba?.close();
    avisar(erro.message, "erro");
  } finally {
    estado.enviando = false;
    desenharCarrinho();
  }
}

/**
 * Leva a aba aberta no clique até a página do Mock quando a URL chega, ou
 * explica nela por que o pedido não seguiu para o pagamento.
 */
function encaminharPagamento(pedido) {
  const aba = estado.abasDePagamento.get(pedido.id);
  if (!aba) return;

  if (aba.closed) {
    estado.abasDePagamento.delete(pedido.id);
    return;
  }

  if (pedido.status === "aguardando_pagamento" && pedido.urlCheckout) {
    aba.location.href = pedido.urlCheckout;
    estado.abasDePagamento.delete(pedido.id);
    return;
  }

  if (ENCERRADOS.has(pedido.status)) {
    aba.document.body.textContent =
      `O pedido ${pedido.id} não seguiu para o pagamento: ${ROTULOS_STATUS[pedido.status]}. ${pedido.detalhe}`;
    estado.abasDePagamento.delete(pedido.id);
  }
}

/**
 * Guarda a versão mais nova do pedido. Como o Gateway manda sempre o pedido
 * inteiro, a versão com o histórico mais longo é a mais recente.
 */
function atualizarPedido(pedido, notificar) {
  const anterior = estado.pedidos.get(pedido.id);

  if (!anterior || pedido.historico.length >= anterior.historico.length) {
    estado.pedidos.set(pedido.id, pedido);
    if (notificar && anterior?.status !== pedido.status) {
      avisar(`${pedido.id}: ${ROTULOS_STATUS[pedido.status] ?? pedido.status}`, TOM_STATUS[pedido.status]);
    }
    desenharPedidos();
  }

  encaminharPagamento(estado.pedidos.get(pedido.id));
}

async function carregarPedidos() {
  let lista;
  try {
    lista = (await graphql(
      `query Pedidos($clienteId: ID!) { pedidos(clienteId: $clienteId) { ${CAMPOS_PEDIDO} } }`,
      { clienteId: estado.clienteId })).pedidos;
  } catch (erro) {
    avisar(erro.message, "erro");
    return;
  }

  const ids = new Set(lista.map((pedido) => pedido.id));
  for (const id of estado.pedidos.keys()) {
    if (!ids.has(id)) estado.pedidos.delete(id);
  }
  for (const pedido of lista) atualizarPedido(pedido, false);
  desenharPedidos();
}

async function cancelarPedido(pedidoId) {
  if (!confirm(`Cancelar o pedido ${pedidoId}? O que estava reservado volta para o estoque.`)) return;

  try {
    const { cancelarPedido: pedido } = await graphql(
      `mutation CancelarPedido($id: ID!, $clienteId: ID!) {
        cancelarPedido(id: $id, clienteId: $clienteId) { ${CAMPOS_PEDIDO} }
      }`,
      { id: pedidoId, clienteId: estado.clienteId });
    atualizarPedido(pedido, true);
  } catch (erro) {
    avisar(erro.message, "erro");
  }
}

function desenharPedidos() {
  const pedidos = [...estado.pedidos.values()]
    .sort((a, b) => new Date(b.criadoEm) - new Date(a.criadoEm));

  $("lista-pedidos").replaceChildren(...(pedidos.length === 0
    ? [el("p", { class: "vazio" }, "Você ainda não fez pedidos.")]
    : pedidos.map(cartaoDePedido)));
}

function cartaoDePedido(pedido) {
  const aguardandoPagamento = pedido.status === "aguardando_pagamento" && pedido.urlCheckout;

  return el("article", { class: "pedido" },
    el("header", { class: "pedido-topo" },
      el("div", {},
        el("strong", {}, pedido.id),
        el("span", { class: "quando" }, horario.format(new Date(pedido.criadoEm)))),
      el("span", { class: `selo ${TOM_STATUS[pedido.status] ?? ""}` }, ROTULOS_STATUS[pedido.status] ?? pedido.status)),
    linhaDoTempo(pedido),
    el("p", { class: "detalhe" }, pedido.detalhe),
    el("ul", { class: "itens-pedido" }, ...pedido.itens.map((item) =>
      el("li", {},
        el("span", {}, `${item.quantidade} × ${item.nome}`),
        el("span", {}, moeda.format(item.precoUnitario * item.quantidade))))),
    el("div", { class: "pedido-rodape" },
      el("strong", {}, `Total ${moeda.format(pedido.total)}`),
      el("div", { class: "acoes" },
        aguardandoPagamento && el("a", {
          class: "botao primario",
          href: pedido.urlCheckout,
          target: "_blank",
          rel: "noopener",
        }, "Ir para o pagamento"),
        !ENCERRADOS.has(pedido.status) && el("button", {
          type: "button",
          class: "botao perigo",
          onclick: () => cancelarPedido(pedido.id),
        }, "Cancelar pedido"))),
    el("details", {
      class: "historico",
      open: estado.historicosAbertos.has(pedido.id),
      ontoggle: (evento) => {
        if (evento.target.open) {
          estado.historicosAbertos.add(pedido.id);
        } else {
          estado.historicosAbertos.delete(pedido.id);
        }
      },
    },
      el("summary", {}, "Histórico"),
      el("ol", {}, ...pedido.historico.map((marca) =>
        el("li", {},
          el("time", {}, horario.format(new Date(marca.quando))),
          ` ${ROTULOS_STATUS[marca.status] ?? marca.status}`,
          marca.detalhe && el("span", { class: "quando" }, ` — ${marca.detalhe}`))))));
}

function situacaoDaEtapa(feita, falhou, atual) {
  if (feita) return "feito";
  if (falhou) return "falhou";
  if (atual) return "atual";
  return "pendente";
}

function linhaDoTempo(pedido) {
  const vistos = new Set(pedido.historico.map((marca) => marca.status));
  const status = pedido.status;

  const etapas = [
    ["Pedido criado", "feito"],
    ["Estoque", situacaoDaEtapa(vistos.has("estoque_confirmado"), status === "sem_estoque", status === "aguardando_estoque")],
    ["Pagamento", situacaoDaEtapa(vistos.has("pagamento_aprovado"), status === "pagamento_recusado",
      status === "estoque_confirmado" || status === "aguardando_pagamento")],
    ["Envio", situacaoDaEtapa(vistos.has("enviado"), false, status === "pagamento_aprovado")],
  ];

  return el("ol", { class: "etapas", "aria-label": "Andamento do pedido" },
    ...etapas.map(([rotulo, situacao]) => el("li", { class: situacao }, rotulo)));
}

/** Mantém a subscription pedidoAtualizado com o Gateway; ao (re)conectar, recarrega os pedidos para não perder mudanças. */
function acompanharPedidos() {
  assinar(
    `subscription PedidoAtualizado($clienteId: ID!) { pedidoAtualizado(clienteId: $clienteId) { ${CAMPOS_PEDIDO} } }`,
    { clienteId: estado.clienteId },
    {
      aoConectar: () => {
        marcarConexao("conectado");
        carregarPedidos();
      },
      aoReceber: (data) => {
        atualizarPedido(data.pedidoAtualizado, true);
        carregarProdutos();
      },
      aoCair: () => marcarConexao("reconectando"),
      aoErro: (mensagem) => {
        marcarConexao("reconectando");
        avisar(mensagem, "erro");
      },
    });
}

/** Troca a subscription promocaoGerada para o e-mail informado; o Gateway só entrega as promoções das categorias em que ele está inscrito. */
function acompanharPromocoes(email) {
  pararPromocoes();
  estado.pararPromocoes = assinar(
    `subscription PromocaoGerada($email: String!) { promocaoGerada(email: $email) { ${CAMPOS_PROMOCAO} } }`,
    { email },
    {
      aoReceber: (data) => receberPromocao(data.promocaoGerada),
      aoErro: (mensagem) => mensagemPromocoes(mensagem, "erro"),
    });
}

function pararPromocoes() {
  estado.pararPromocoes?.();
  estado.pararPromocoes = null;
}

function receberPromocao(promocao) {
  estado.promocoes.unshift(promocao);
  desenharPromocoes();
  avisar(`Promoção: ${promocao.nome} de ${moeda.format(promocao.precoDe)} por ${moeda.format(promocao.precoPor)}.`, "sucesso");
  carregarProdutos();
}

function desenharPromocoes() {
  $("lista-promocoes").replaceChildren(...(estado.promocoes.length === 0
    ? [el("p", { class: "vazio" }, "Nenhuma promoção recebida nesta visita.")]
    : estado.promocoes.map(cartaoDePromocao)));
}

function cartaoDePromocao(promocao) {
  const categoria = CATEGORIAS.find((c) => c.codigo === promocao.categoria);
  return el("article", { class: "promocao" },
    el("span", { class: "etiqueta" }, `Categoria ${promocao.categoria}${categoria ? ` · ${categoria.nome}` : ""}`),
    el("span", { class: "selo-promocao" }, `−${promocao.desconto}%`),
    el("h3", {}, promocao.nome),
    el("p", { class: "preco" },
      el("s", { class: "preco-antigo" }, moeda.format(promocao.precoDe)),
      moeda.format(promocao.precoPor)),
    el("p", { class: "quando" }, `Válida até ${horario.format(new Date(promocao.validaAte))}`));
}

function desenharCategoriasDePromocao() {
  $("categorias").append(...CATEGORIAS.map((categoria) =>
    el("label", { class: "opcao" },
      el("input", { type: "checkbox", name: "categoria", value: categoria.codigo }),
      `${categoria.codigo} · ${categoria.nome}`)));
}

function mensagemPromocoes(texto, tom) {
  const mensagem = $("mensagem-promocoes");
  mensagem.textContent = texto;
  mensagem.className = `mensagem ${tom}`;
}

async function inscrever(evento) {
  evento.preventDefault();

  const campo = $("email");
  if (!campo.reportValidity()) return;

  const categorias = [...document.querySelectorAll('input[name="categoria"]:checked')].map((caixa) => caixa.value);
  if (categorias.length === 0) {
    mensagemPromocoes("Escolha pelo menos uma categoria.", "erro");
    return;
  }

  try {
    const { registrarInteresse: dados } = await graphql(
      `mutation RegistrarInteresse($email: String!, $categorias: [String!]!) {
        registrarInteresse(email: $email, categorias: $categorias) { email categorias }
      }`,
      { email: campo.value.trim(), categorias });
    guardar("loja.email", dados.email);
    acompanharPromocoes(dados.email);
    mensagemPromocoes(
      `Pronto: ${dados.email} vai receber aqui as promoções das categorias ${dados.categorias.join(", ")}.`, "sucesso");
  } catch (erro) {
    mensagemPromocoes(erro.message, "erro");
  }
}

async function cancelarInscricao() {
  const campo = $("email");
  if (!campo.reportValidity()) return;

  try {
    const { cancelarInteresse: dados } = await graphql(
      `mutation CancelarInteresse($email: String!) { cancelarInteresse(email: $email) { email } }`,
      { email: campo.value.trim() });
    pararPromocoes();
    mensagemPromocoes(`${dados.email} não vai mais receber promoções.`, "sucesso");
  } catch (erro) {
    mensagemPromocoes(erro.message, "erro");
  }
}

function iniciar() {
  $("cliente-id").textContent = estado.clienteId;

  const nome = $("nome-cliente");
  nome.value = lerArmazenado("loja.nome") ?? "";
  nome.addEventListener("change", () => guardar("loja.nome", nome.value.trim()));
  const email = lerArmazenado("loja.email");
  $("email").value = email ?? "";

  $("finalizar").addEventListener("click", finalizarPedido);
  $("form-promocoes").addEventListener("submit", inscrever);
  $("cancelar-inscricao").addEventListener("click", cancelarInscricao);

  desenharFiltros();
  desenharCategoriasDePromocao();
  desenharCarrinho();
  desenharPedidos();
  desenharPromocoes();
  carregarProdutos();
  acompanharPedidos();
  if (email) acompanharPromocoes(email);
}

iniciar();
