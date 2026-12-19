<img src="assets/icon.svg" width="56" height="56" alt="">

# DocFlow

O DocFlow lê as caixas de e-mail do escritório, pega os anexos, entende o que cada documento é e guarda tudo organizado, com nome padronizado e histórico de cada passo.

A ideia nasceu de uma rotina comum em contabilidades, imobiliárias e departamentos administrativos: alguém passa a manhã baixando PDFs, renomeando arquivos e digitando valores em planilha. O DocFlow faz essa parte.

![Painel do DocFlow](docs/screenshots/painel.png)

## O que ele faz

- **Lê Gmail, Outlook e qualquer IMAP.** Funciona com senha de app ou OAuth2, e as credenciais ficam criptografadas no banco.
- **Extrai o texto de PDFs e imagens.** Usa a camada de texto quando existe e OCR (Tesseract, em português) quando o documento é digitalizado.
- **Classifica o documento:** nota fiscal, boleto, contrato, recibo, extrato, holerite, comprovante, guia de imposto ou outros.
- **Extrai os dados que importam:** emissor, CNPJ/CPF validados, datas de emissão e vencimento, valor total, número, chave de acesso da NF-e e linha digitável do boleto.
- **Renomeia e organiza** os arquivos por um modelo configurável, por exemplo `nota-fiscal/2026/11/2026-11-05_nota-fiscal_ACME-LTDA_1234,56.pdf`.
- **Exporta para Excel** com os mesmos filtros da tela.
- **Registra cada etapa** (recebido, classificado, renomeado, baixado, exportado ou com erro) num histórico consultável.
- **Ignora duplicatas:** o mesmo anexo recebido várias vezes vira um documento só.
- **Controla quem entra.** Cada pessoa tem login próprio, como administrador ou membro, e tudo o que faz fica no histórico com o e-mail dela.

| Documentos | Detalhe do documento | Celular |
|---|---|---|
| ![Lista de documentos](docs/screenshots/documentos.png) | ![Detalhe com dados extraídos e histórico](docs/screenshots/detalhe.png) | ![Painel no celular](docs/screenshots/mobile.png) |

## Arquitetura

```mermaid
flowchart LR
    mail[Gmail / Outlook / IMAP] --> worker
    web[Painel React] -->|REST| api

    subgraph Go
        api[API]
        worker[Worker]
    end

    api -->|jobs| redis[(Redis Streams)]
    redis --> worker
    worker -->|POST /extract| extractor[Extractor Python<br/>PyMuPDF · Tesseract]
    api --> pg[(PostgreSQL)]
    worker --> pg
    api --> storage[(Disco ou S3)]
    worker --> storage
```

- **`api/` (Go):** um binário com dois modos. `docflow api` serve a API REST. `docflow worker` lê as caixas de e-mail e processa a fila. Os workers podem rodar em várias instâncias, e um job abandonado por um worker que caiu volta para a fila.
- **`extractor/` (Python):** extração de texto, OCR, classificação e campos, atrás de um único endpoint. As regras de classificação são transparentes (as pontuações vão para o histórico) e podem ser trocadas por um modelo de ML sem mexer no Go.
- **`web/` (React + Vite):** painel, documentos, caixas de e-mail, auditoria e usuários.

## Rodando

Você precisa de Docker com Compose.

```sh
cp .env.example .env
echo "DOCFLOW_SECRET_KEY=$(openssl rand -base64 32)" >> .env
docker compose up -d --build
```

Abra http://localhost:3000. Na primeira visita o DocFlow pede para criar a conta de administrador. Depois, para testar sem configurar e-mail, arraste alguns PDFs em **Enviar arquivos**.

Para conectar uma caixa, use **Caixas de e-mail → Adicionar caixa**:

- **Gmail:** use uma senha de app (com verificação em duas etapas ativada).
- **Microsoft 365:** precisa de OAuth2, porque a Microsoft desativou senha no IMAP.

As demais opções (armazenamento S3, modelo de nome, intervalo de leitura) estão comentadas em [`.env.example`](.env.example).

## Acesso e usuários

<img src="docs/screenshots/login.png" width="640" alt="Tela de login do DocFlow">

São dois perfis. **Membros** enviam, consultam, baixam, reprocessam e exportam documentos. **Administradores** também conectam e removem caixas de e-mail e gerenciam as contas na página **Usuários**.

- As senhas são guardadas com Argon2id e precisam ter pelo menos 10 caracteres.
- A sessão fica num cookie `HttpOnly` e vale por 7 dias. Ela também expira depois de 12 horas sem uso.
- Depois de algumas senhas erradas seguidas, o login daquele e-mail fica bloqueado por 15 minutos.
- Trocar ou redefinir uma senha, ou desativar uma conta, encerra as sessões abertas dessa conta.

Para criar contas ou recuperar o acesso pelo terminal do servidor:

```sh
docker compose exec api docflow user create -email ana@escritorio.com.br -name "Ana Souza" -role admin
docker compose exec api docflow user reset-password -email ana@escritorio.com.br
docker compose exec api docflow user list
```

## Desenvolvimento

```sh
docker compose up -d postgres redis
cd extractor && uv sync && uv run uvicorn app.main:app --reload --port 8000
cd api && go run ./cmd/docflow api      # e, em outro terminal: go run ./cmd/docflow worker
cd web && npm install && npm run dev    # proxy de /api para :8080
```

Testes:

```sh
cd api && go test -race ./...    # nomes de arquivo, IMAP em memória, XOAUTH2, senhas e sessões
cd extractor && uv run pytest    # campos, classificação e OCR de PDF digitalizado
```

## Antes de colocar em produção

Sirva o painel por HTTPS: coloque um proxy com TLS (Caddy, Traefik, nginx) na frente da porta web e mantenha `DOCFLOW_COOKIE_SECURE=auto` se ele enviar `X-Forwarded-Proto`, ou use `true`. A porta da API fica presa ao `localhost` de propósito. Também estão no radar:

- o botão "Conectar com Google/Microsoft", para não precisar colar o refresh token;
- separação por cliente do escritório;
- correção manual de tipo e campos pelo painel;
- uma política de retenção alinhada à LGPD.
