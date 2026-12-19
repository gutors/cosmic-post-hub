# Guia de Deploy na VPS (Hostinger KVM 2) & Setup das APIs

## 1. Preparar a VPS Hostinger KVM 2 (8 GB RAM / 8 TB Banda)

1. Aponte um subdomínio no DNS do seu domínio (ex.: `post.seudominio.com.br`) com um registro **`A`** para o IP público da sua VPS.
2. Na VPS (Ubuntu 24.04), instale Docker + Docker Compose (ou use o template Docker da própria Hostinger).
3. Edite o arquivo `Caddyfile` colocando o seu subdomínio real.
4. Copie `.env.example` para `.env` e gere chaves seguras:
   ```bash
   openssl rand -hex 32   # use em TOKEN_ENCRYPTION_KEY
   openssl rand -hex 32   # use em MEDIA_SIGNING_SECRET
   ```
5. Suba tudo com um único comando:
   ```bash
   docker compose up -d --build
   ```
6. Acesse `https://post.seudominio.com.br` — o Caddy gera o certificado HTTPS automaticamente! Na primeira abertura, crie seu usuário admin e depois adicione o segundo login da equipe em **Contas**.

> **Consumo estimado na VPS:** ~25 MB (Go + SQLite) + ~20 MB (Caddy) = **< 60 MB de RAM total** (menos de 1% dos 8 GB da sua KVM 2).

---

## 2. Configurar as 3 APIs Oficiais (100% Gratuitas)

### A. Meta (Instagram + Facebook Page)
1. Acesse [developers.facebook.com](https://developers.facebook.com/) → **Meus Apps** → **Criar App** → tipo **Empresas (Business)**.
2. Adicione os produtos **Instagram Graph API** e **Facebook Login for Business**.
3. Em **Configurações → Básico**, copie `ID do aplicativo` (`META_APP_ID`) e `Chave secreta` (`META_APP_SECRET`).
4. Em **Facebook Login → Configurações**, adicione em *URIs de redirecionamento OAuth válidos*:
   ```text
   https://post.seudominio.com.br/oauth/meta/callback
   ```
5. **Importante (sem precisar de App Review):** Mantenha o app em **Modo de Desenvolvimento (Development Mode)** e adicione os perfis de vocês dois em **Funções do app → Funções** como Administradores/Testadores.
6. Garanta que o `@cosmicaventura` esteja como **Conta Profissional (Criador ou Comercial)** vinculado à Página do Facebook da Cosmic Aventura. Os perfis de Collab (`@tudosobremaragogi`, `@brasileirosnovietna`, `@cosmicaventuratravel`) só precisam ser públicos e ter convites de colaboração habilitados.

### B. Google Cloud (YouTube Data API v3)
1. Acesse [console.cloud.google.com](https://console.cloud.google.com/) → crie um projeto → ative a **YouTube Data API v3**.
2. Configure a **Tela de permissão OAuth** (Externo) e adicione o e-mail do canal Cosmic Aventura em **Usuários de teste**.
3. Em **Credenciais → Criar credenciais → ID do cliente OAuth (Aplicativo da Web)**:
   - URI de redirecionamento autorizado:
     ```text
     https://post.seudominio.com.br/oauth/youtube/callback
     ```
4. Copie `GOOGLE_CLIENT_ID` e `GOOGLE_CLIENT_SECRET` para o `.env`.
   - *Dica:* Em modo *Testing*, o Google expira o refresh token a cada 7 dias. Quando quiser renovar sem expirar, basta clicar em "Publicar app" na tela de consentimento OAuth.

### C. TikTok Developer Portal (Content Posting API)
1. Acesse [developers.tiktok.com](https://developers.tiktok.com/) → crie um App → adicione **Login Kit** e **Content Posting API**.
2. Em **Redirect URI**, adicione:
   ```text
   https://post.seudominio.com.br/oauth/tiktok/callback
   ```
3. Copie `Client Key` (`TIKTOK_CLIENT_KEY`) e `Client Secret` (`TIKTOK_CLIENT_SECRET`) para o `.env`.
4. **Uso imediato (Dia 1):** Deixe o seletor do Composer em **Inbox / Rascunho** — funciona imediatamente sem auditoria, enviando o vídeo pronto para a caixa de entrada do TikTok no celular.
5. **Para liberar Direct Post público (Opcional):** Quando quiser publicar direto no feed público sem abrir o celular, verifique o domínio `post.seudominio.com.br` (ou `media.seudominio.com.br` se usar R2) no portal do TikTok e envie um vídeo curto gravando a tela do Composer (que já inclui o seletor de privacidade exigido) para a **Direct Post Audit**.

### D. Gemini AI (Adaptação Automática de Legendas)
1. Gere uma chave gratuita em [aistudio.google.com/apikey](https://aistudio.google.com/apikey) e coloque em `GEMINI_API_KEY` no `.env`.

### E. Cloudflare R2 (Opcional — Se quiser zerar banda da VPS)
1. No painel da Cloudflare → **R2 Object Storage** → crie o bucket `cosmic-media` e vincule um domínio público (ex.: `media.seudominio.com.br`).
2. Mude `STORAGE_DRIVER=r2` e preencha `R2_ACCOUNT_ID`, `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY` e `R2_PUBLIC_URL` no `.env`.
