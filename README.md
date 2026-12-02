# E-commerce em microsserviços

![Pedido acompanhado ao vivo: estoque confirmado, pagamento aprovado no provedor externo e pedido enviado](docs/demo/ecommerce-demo.gif)

O vídeo completo da demonstração, de ponta a ponta, está no meu portfólio.

Loja virtual dividida em microsserviços. O frontend web fala com um API
Gateway por um único endpoint GraphQL (`/graphql`): queries, mutations e
subscriptions, que levam ao navegador, em tempo real, as mudanças de status dos
pedidos e as promoções das categorias em que o consumidor se inscreveu. O
Gateway consulta os produtos na API GraphQL do Estoque. Os serviços de domínio
conversam só por eventos no RabbitMQ, todos assinados com RSA. O pagamento
passa por um provedor externo simulado, que avisa o resultado por webhook.

Regra de linguagem: o que fala com o RabbitMQ é Go; o que não fala (Mock de
Pagamento e servidor do frontend) é Python; o frontend é HTML, CSS e
JavaScript.

## Tecnologias

| Parte | Tecnologia |
|---|---|
| Microsserviços | Go 1.26 com `net/http`; webhook do Pagamento em REST |
| GraphQL | `github.com/graph-gophers/graphql-go` (schema em SDL, resolvers como métodos Go) no Gateway e no Estoque; o Gateway é cliente GraphQL do Estoque |
| Mensageria | RabbitMQ 3.13 em Docker Compose; cliente `github.com/rabbitmq/amqp091-go` |
| Assinatura dos eventos | RSA 2048 com SHA-256 (PKCS#1 v1.5), pacote `crypto/rsa` |
| Persistência | SQLite pelo `modernc.org/sqlite` (Go puro, sem cgo), um banco por serviço |
| Tempo real | GraphQL Subscriptions pelo protocolo [graphql-sse](https://github.com/enisdenjo/graphql-sse/blob/master/PROTOCOL.md), modo de conexões distintas (`text/event-stream`) |
| Frontend | HTML, CSS e JavaScript sem framework (`fetch` com leitura do stream, `localStorage`), servido pelo `http.server` do Python |
| Provedor de pagamento | Python 3 com Flask 3.1 e `requests`, em venv |
| Testes | `go test` com `httptest` e SQLite temporário; `unittest` com o cliente de teste do Flask |

## Arquitetura

```
Frontend (HTML/CSS/JS, :5173)
   │  GraphQL: queries, mutations e subscriptions (graphql-sse)
   ▼
Principal / API Gateway (Go, :8080) ──GraphQL──▶ Estoque (Go, :8081, SQLite)
   │  ▲
   ▼  │   exchange eCommerce no RabbitMQ (eventos assinados com RSA)
   ├────────────┬──────────────────┬────────────┐
Estoque     Pagamento (Go, :8082)  Entrega     Promoções (Go, SQLite)
               │  ▲
 cria cobrança │  │ webhook
               ▼  │
       Mock de Pagamento (Python, :8090) ◀── aba aberta pelo navegador
```

| Processo | Linguagem | Porta | Comando | Papel |
|---|---|---|---|---|
| Frontend | HTML/CSS/JS | 5173 | `make frontend` | catálogo, carrinho, acompanhamento dos pedidos, inscrição e recebimento de promoções |
| Principal (API Gateway) | Go | 8080 | `make principal` | API GraphQL do frontend, subscriptions, eventos das ações do usuário |
| Estoque | Go | 8081 | `make estoque` | saldo, reservas e preços promocionais no SQLite, API GraphQL de produtos |
| Pagamento | Go | 8082 | `make pagamento` | cria a cobrança no Mock, recebe o webhook |
| Entrega | Go | — | `make entrega` | emite nota fiscal e despacha |
| Promoções | Go | — | `make promocoes` | guarda as inscrições no SQLite, cria as promoções e publica `promocao.gerada` |
| Mock de Pagamento | Python (Flask) | 8090 | `make mock-pagamento` | provedor de pagamento externo: página com "Aprovado" e "Recusado" |
| RabbitMQ | — | 5672 / 15672 | `make broker` | broker; painel em http://localhost:15672 (guest / guest) |

## Estrutura do repositório

```
cmd/                  um main por microsserviço (principal, estoque, pagamento, entrega, promocoes)
internal/
  servicos/           a regra de cada microsserviço
    principal/        API Gateway: schema e resolvers GraphQL, hubs das subscriptions, registro dos pedidos, cliente GraphQL do Estoque
    estoque/          regras de reserva, repositório SQLite (saldo, reservas, promoções), API GraphQL
    pagamento/        cliente do provedor, estado das cobranças, rota do webhook
    entrega/          nota fiscal e despacho
    promocoes/        inscrições no SQLite, geração e publicação das promoções
  comum/              o que todos os microsserviços usam
    evento/           envelope, routing keys, filas e payloads: o contrato entre os serviços
    mensageria/       conexão, publicador e consumidor do RabbitMQ (assina e valida)
    cripto/           chaves RSA, assinatura e verificação
    rest/             o que as APIs HTTP têm em comum (porta, JSON, servidor junto do consumidor)
    gql/              endpoint /graphql (JSON e graphql-sse), cliente GraphQL e erros com código
    catalogo/         catálogo fixo: carga inicial do Estoque e base das promoções
mock-pagamento/       provedor de pagamento externo (Flask)
web/                  frontend
chaves/               par de chaves RSA de cada serviço
```

## Como rodar

Pré-requisitos: Go 1.26+, Docker, Python 3 com venv (no Ubuntu,
`sudo apt install python3-venv`) e `make`.

Uma vez só:

```bash
make mock-instalar                      # venv do Mock com Flask e requests
```

Um `.env` na raiz, se existir, é carregado pelo Makefile em todo `make` (está
no `.gitignore`) e serve para fixar as variáveis de ambiente do fim deste
documento.

Depois, um processo por terminal, nesta ordem:

```bash
make broker
make estoque
make mock-pagamento        # antes do Pagamento
make pagamento
make entrega
make promocoes             # na demonstração: PROMOCOES_INTERVALO=20s make promocoes
make principal
make frontend
```

Abra http://localhost:5173. Os serviços Go tentam conectar no broker por até
1 minuto, então podem subir enquanto o RabbitMQ ainda inicia. `Ctrl+C` encerra
qualquer processo e `make` sozinho lista todos os comandos.

## Fluxo de um pedido

1. O frontend lista os produtos com a query `produtos` no Gateway, que consulta
   a query `produtosDisponiveis` do Estoque.
2. Ao abrir a página, o frontend assina `pedidoAtualizado(clienteId)`.
3. Ao finalizar, o frontend abre uma aba de "aguardando pagamento" e chama a
   mutation `criarPedido` com `clienteId` e os itens (só produto e quantidade).
   O Gateway busca nome e preço no Estoque pela query `produto(id)` (já com o
   desconto, se houver promoção válida), registra o pedido, publica
   `pedido.criado` e devolve o pedido.
4. O Estoque reserva os itens numa transação e publica `pedido.estoque_ok`, ou
   `estoque.indisponivel` sem mexer no saldo.
5. O Pagamento cria a cobrança no Mock (`POST /cobrancas`, informando a URL do
   seu webhook) e publica `pagamento.pendente` com a `url_checkout`. O Gateway
   repassa pela subscription, e o frontend leva a aba aberta no passo 3 até a
   página do Mock.
6. O comprador clica em "Pagamento Aprovado" ou "Pagamento Recusado". O servidor
   do Mock faz `POST` no webhook do Pagamento, que publica `pagamento.aprovado`
   ou `pagamento.recusado`.
7. A Entrega recebe `pagamento.aprovado` e publica `pedido.enviado`.
8. Em recusa ou falta de estoque, o Gateway publica `pedido.excluido`: o Estoque
   devolve a reserva e o Pagamento cancela a cobrança pendente.

Cada mudança chega ao navegador pela subscription `pedidoAtualizado`. Os status,
como códigos estáveis:

| Status | Evento que leva a ele | Encerrado |
|---|---|---|
| `aguardando_estoque` | mutation `criarPedido` | não |
| `estoque_confirmado` | `pedido.estoque_ok` | não |
| `aguardando_pagamento` | `pagamento.pendente` (traz `url_checkout`) | não |
| `pagamento_aprovado` | `pagamento.aprovado` | não |
| `enviado` | `pedido.enviado` | sim |
| `sem_estoque` | `estoque.indisponivel` | sim |
| `pagamento_recusado` | `pagamento.recusado` | sim |
| `cancelado` | mutation `cancelarPedido` | sim |

Um pedido encerrado ignora eventos que cheguem depois.

## Eventos

Todos passam pela exchange `eCommerce`, do tipo `direct`:

| Routing key | Produtor | Consumidores |
|---|---|---|
| `pedido.criado` | Principal | Estoque |
| `pedido.excluido` | Principal | Estoque, Pagamento |
| `pedido.estoque_ok` | Estoque | Pagamento, Principal |
| `estoque.indisponivel` | Estoque | Principal |
| `pagamento.pendente` | Pagamento | Principal |
| `pagamento.aprovado` | Pagamento | Entrega, Principal |
| `pagamento.recusado` | Pagamento | Principal |
| `pedido.enviado` | Entrega | Principal |
| `interesse.promocao` | Principal | Promoções |
| `interesse.cancelado` | Principal | Promoções |
| `promocao.gerada` | Promoções | Estoque, Principal |

Cada processo tem a sua fila durável: `principal.status`, `estoque.pedidos`,
`pagamento.estoque_ok`, `entrega.pagamentos` e `promocoes.interesses`.

## API do Gateway (`POST :8080/graphql`)

Um único endpoint. O CORS libera as origens de `FRONTEND_ORIGEM`. Uma
requisição comum recebe um JSON `{data, errors}`; com
`Accept: text/event-stream`, a operação é transmitida pelo graphql-sse.

| Tipo | Campo | Uso |
|---|---|---|
| Query | `produtos` | produtos com saldo, consultados no Estoque |
| Query | `pedidos(clienteId)` | pedidos do cliente |
| Mutation | `criarPedido(clienteId, cliente, itens: [{produtoId, quantidade}])` | cria o pedido e publica `pedido.criado` |
| Mutation | `cancelarPedido(id, clienteId)` | publica `pedido.excluido` e marca o pedido como cancelado |
| Mutation | `registrarInteresse(email, categorias)` | publica `interesse.promocao`; inscrever de novo troca as categorias |
| Mutation | `cancelarInteresse(email)` | publica `interesse.cancelado` |
| Subscription | `pedidoAtualizado(clienteId)` | cada mudança de estado dos pedidos do cliente |
| Subscription | `promocaoGerada(email)` | cada promoção gerada numa categoria em que o e-mail está inscrito |

Os erros vêm em `errors[].message`, com o tipo em `errors[].extensions.code`:

| Código | Quando |
|---|---|
| `ENTRADA_INVALIDA` | validação (item, e-mail, categoria, `clienteId` vazio) |
| `NAO_ENCONTRADO` | pedido de outro cliente ou inexistente |
| `CONFLITO` | cancelar pedido já encerrado |
| `INDISPONIVEL` | Estoque ou broker fora do ar |

Exemplo de subscription:

```bash
curl -N http://localhost:8080/graphql \
  -H 'Content-Type: application/json' -H 'Accept: text/event-stream' \
  -d '{"query":"subscription { pedidoAtualizado(clienteId: \"cliente-1\") { id status urlCheckout } }"}'
```

O stream manda um evento `next` por mudança, um comentário a cada 15 s para a
conexão não cair por inatividade e `complete` quando a subscription termina:

```
event: next
data: {"data":{"pedidoAtualizado":{"id":"PED-942622","status":"aguardando_pagamento","urlCheckout":"http://localhost:8090/checkout/COB-da52a7e0"}}}

:
```

O `clienteId` é gerado pelo frontend na primeira visita e guardado no
navegador; é ele que liga a subscription aos pedidos do cliente. Duas abas do
mesmo navegador recebem as mesmas mudanças.

## APIs entre serviços

| Serviço | Operação | Uso |
|---|---|---|
| Estoque | `POST /graphql`, query `produtosDisponiveis` | produtos com `quantidade > 0`; `preco` é o que vale agora e `precoOriginal` aparece quando há promoção |
| Estoque | `POST /graphql`, query `produto(id)` | produto com qualquer saldo (o Gateway busca o preço aqui); nulo se não existe |
| Mock | `POST /cobrancas` `{pedido_id, valor, webhook_url}` | 201 `{cobranca_id, url_checkout}` |
| Mock | `GET /checkout/{id}` | página com os dois botões |
| Mock | `POST /checkout/{id}` | o servidor do Mock chama o webhook; 409 se já decidida |
| Pagamento | `POST /webhook/pagamento` `{cobranca_id, pedido_id, status}` | 200 (também para aviso repetido); 400 status inválido; 404 cobrança desconhecida |

## Promoções

O frontend inscreve um e-mail em uma ou mais categorias (mutation
`registrarInteresse`) e assina `promocaoGerada(email)`. Inscrever de novo troca
as categorias; cancelar remove todas. O Promoções guarda as inscrições no
SQLite e, a cada `PROMOCOES_INTERVALO` (padrão `2m`), sorteia um produto entre
as categorias que têm inscritos e um desconto de 5% a 44%, válido por 1 a 9
horas. Então publica `promocao.gerada`, com o produto, os preços e os e-mails
inscritos na categoria:

1. O Estoque, dono do preço, guarda o preço promocional com a validade; até lá,
   as consultas de produto (e com elas os pedidos montados pelo Gateway) usam o
   preço com desconto. O desconto vale para qualquer cliente; a notificação só
   avisa os interessados.
2. O Principal entrega a promoção às subscriptions `promocaoGerada` de cada
   e-mail da lista. Quem sabe quem está inscrito em quê é só o Promoções; o
   Gateway não guarda inscrições.

Uma promoção nova para o mesmo produto substitui a anterior. A notificação só
chega a quem está com a página aberta: não há fila de promoções perdidas.

## Assinatura digital

Todo evento carrega no envelope o campo `signature`: o SHA-256 do evento (sem
esse campo) assinado com a chave privada RSA de quem publicou. Quem consome
confere com a chave pública do `produtor` declarado e descarta o evento se não
bater.

Para ver um evento falso sendo descartado, publique pelo painel do RabbitMQ
(*Exchanges* → `eCommerce` → *Publish message*), com a routing key
`pedido.criado` e o payload:

```json
{"id":"falso","tipo":"pedido.criado","produtor":"principal","timestamp":"agora","dados":{"pedido_id":"PED-FALSO","itens":[]},"signature":"AAAA"}
```

O log do Estoque mostra `assinatura inválida no evento pedido.criado vindo de
"principal", DESCARTADO`. Com `VERIFICAR_ASSINATURA=off make estoque`, a mesma
mensagem é aceita e recusada por outro motivo (`pedido sem itens`).

## Persistência

| Dado | Onde |
|---|---|
| Produtos, saldo, reservas e preços promocionais | `estoque.db` (SQLite), criado com o catálogo abaixo na primeira execução |
| Inscrições em promoções | `promocoes.db` (SQLite) |
| Pedidos do Gateway, cobranças do Pagamento e do Mock | memória: reiniciar o processo apaga |

`make zerar` apaga os dois bancos: o Estoque volta às quantidades e aos preços
iniciais e ninguém fica inscrito.

| Código | Produto | Categoria | Preço | Estoque inicial |
|---|---|---|---|---|
| P001 | Notebook Gamer 16GB | A | R$ 4.500,00 | 10 |
| P002 | Mouse sem fio | A | R$ 150,00 | 50 |
| P003 | Teclado mecânico | A | R$ 320,00 | 25 |
| P004 | Cafeteira expresso | B | R$ 280,00 | 15 |
| P005 | Liquidificador 900W | B | R$ 190,00 | 20 |
| P006 | Air Fryer 5L | B | R$ 450,00 | 8 |
| P007 | Camiseta algodão | C | R$ 79,90 | 100 |
| P008 | Tênis de corrida | C | R$ 350,00 | 30 |
| P009 | Mochila 30L | C | R$ 210,00 | 12 |

## Decisões de projeto

- **Eventos entre serviços, chamadas síncronas só nas bordas.** O GraphQL
  aparece entre frontend e Gateway e entre Gateway e Estoque (consulta de
  produtos); o REST, só entre Pagamento e Mock. Todo o resto passa pelo
  RabbitMQ.
- **`criarPedido` devolve o pedido em `aguardando_estoque`.** Ele é processado
  de forma assíncrona; o resultado chega pela subscription.
- **Subscriptions por graphql-sse, não WebSocket.** Cada subscription é um
  `POST` com `Accept: text/event-stream` no mesmo `/graphql`; não precisa de
  biblioteca de WebSocket nem de máquina de estados de protocolo.
- **O preço vem do Estoque.** O frontend manda só produto e quantidade; o
  Gateway busca nome e preço (já com promoção) no Estoque.
- **Quem decide se há estoque é o Estoque**, numa transação que confere o saldo
  e baixa a reserva de uma vez. O Gateway não confere saldo.
- **A URL do pagamento chega por evento** (`pagamento.pendente`), porque ela só
  existe depois que o estoque confirma, quando a resposta do `POST` já foi.
- **Status como códigos estáveis** (`aguardando_pagamento`, …): o frontend
  decide por eles e traduz para o texto que mostra.
- **Idempotência:** reentrega de evento ou webhook repetido não reserva, não
  cobra e não publica duas vezes.
- **Pedido encerrado ignora eventos atrasados**, e o Pagamento cancela a
  cobrança de um pedido excluído, para um pedido cancelado não ser despachado.
- **As subscriptions nunca travam o consumidor do RabbitMQ:** cada assinatura
  tem uma fila curta; a que não acompanha é derrubada (o stream termina com
  `complete`), e o navegador reassina e busca o estado atual.
- **O filtro das promoções usa a lista de inscritos que vem no evento**, para
  as inscrições continuarem tendo um dono só, o Promoções.

## Limitações conhecidas

- Pedidos (Gateway) e cobranças (Pagamento e Mock) ficam em memória: reiniciar
  o processo apaga.
- Não há login: o `cliente_id` gerado no navegador identifica o cliente.
- O webhook do Mock não é autenticado; provedores reais assinam o webhook (por
  exemplo, com HMAC).
- Preços em ponto flutuante, como no Trab1; o certo seria centavos inteiros.
- A subscription `promocaoGerada` recebe só o e-mail, sem autenticação: quem
  souber um e-mail inscrito recebe as promoções dele.
- Ao receber uma promoção, o frontend recarrega o catálogo; como Estoque e
  Principal consomem o evento ao mesmo tempo, o preço novo pode só aparecer
  no próximo recarregamento.

## Roteiro de demonstração

Com tudo no ar (de preferência depois de `make zerar`):

1. **Catálogo vindo do Estoque:** abra o frontend; o log do Estoque mostra a
   query `produtosDisponiveis` feita pelo Gateway.
2. **Pedido completo:** adicione um produto e finalize. A nova aba vai para o
   Mock; clique em "Pagamento Aprovado". Em "Meus pedidos" o status passa por
   Estoque confirmado → Aguardando pagamento → Pagamento aprovado → Pedido
   enviado, sem recarregar a página.
3. **Pagamento recusado:** repita e clique em "Pagamento Recusado". O pedido
   fica recusado e o log do Estoque mostra os itens devolvidos.
4. **Sem estoque:** peça 9 Air Fryers (`P006` começa com 8).
5. **Cancelamento:** finalize um pedido, feche a aba do Mock sem pagar e use
   "Cancelar pedido". O Estoque devolve a reserva e o Pagamento cancela a
   cobrança.
6. **Persistência:** reinicie o Estoque; o saldo continua o mesmo.
7. **Duas abas:** abra o frontend em duas abas e faça um pedido; as duas
   atualizam.
8. **Promoções:** com `PROMOCOES_INTERVALO=20s make promocoes`, inscreva um
   e-mail numa categoria; a promoção aparece em "Promoções recebidas", e o log
   do Estoque mostra a promoção registrada. Inscreva outro e-mail, numa outra
   categoria, em outra aba: cada aba só recebe as promoções das suas
   categorias. O produto aparece com o preço riscado e um pedido dele sai com
   o preço promocional. Cancele a inscrição e as notificações param.
9. **Assinatura:** publique o evento falso da seção acima.

## Testes

```bash
make teste                              # Go, sem precisar do broker
make teste-mock                         # Mock de Pagamento (unittest)
go test -race ./internal/servicos/principal/   # concorrência do Gateway (precisa de gcc)
```

Os serviços recebem publicador, provedor, Estoque e avisos por interface,
e os testes injetam versões falsas. Os bancos de teste são SQLite temporários.

## Variáveis de ambiente

| Variável | Padrão | Quem usa |
|---|---|---|
| `RABBITMQ_URL` | `amqp://guest:guest@localhost:5672/` | todos os serviços Go |
| `CHAVES_DIR` | `chaves` | todos os serviços Go |
| `VERIFICAR_ASSINATURA` | ligada | consumidores; `off` aceita eventos sem validar |
| `GATEWAY_PORTA` | `8080` | Principal |
| `ESTOQUE_URL` | `http://localhost:8081` | Principal |
| `FRONTEND_ORIGEM` | `http://localhost:5173,http://127.0.0.1:5173` | Principal (CORS) |
| `ESTOQUE_PORTA` | `8081` | Estoque |
| `ESTOQUE_BANCO` | `estoque.db` | Estoque |
| `PAGAMENTO_PORTA` | `8082` | Pagamento |
| `PAGAMENTO_WEBHOOK_URL` | `http://localhost:8082/webhook/pagamento` | Pagamento |
| `MOCK_PAGAMENTO_URL` | `http://localhost:8090` | Pagamento |
| `MOCK_PORTA` | `8090` | Mock |
| `MOCK_URL_PUBLICA` | `http://localhost:8090` | Mock (monta a `url_checkout`) |
| `PROMOCOES_BANCO` | `promocoes.db` | Promoções |
| `PROMOCOES_INTERVALO` | `2m` | Promoções |

## Chaves

```
chaves/
  <serviço>/
    privada.pem   assina o que o serviço publica
    publicas/     chaves públicas de todos, para validar o que chega
```

São pares RSA de 2048 bits em PEM, versionados para todos usarem o mesmo
conjunto.
