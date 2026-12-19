# Deploy na AWS EC2 (Mesma Instância do Astrocabala) via GitHub Actions

O projeto já segue **100% o mesmo padrão** do `astrocabala`:
- **Zero conflito de portas** (usa seu próprio `cloudflared` via Cloudflare Tunnel apontando para `app:8080`, sem abrir portas 80/443 na EC2).
- **Deploy automático no `git push origin main`** via **GitHub Actions (AWS OIDC + AWS SSM)** atualizando `/opt/cosmic-post-hub`.
- **Consumo estimado:** ~25 MB RAM (binário Go + SQLite) + ~20 MB (`cloudflared`) — cabe com folga ao lado do `portal-autoconhecimento`.

---

## Passo 1 — Liberar este repositório na IAM Role existente (AWS IAM)

Você **não precisa criar outra Role**. Basta permitir o novo repositório na **Trust Policy** da role que você já usa no `astrocabala` (ex.: `github-actions-portal-deploy`):

1. No Console AWS, abra **IAM → Roles → `github-actions-portal-deploy` → Trust relationships → Edit trust policy**.
2. Em `StringEquals` / `StringLike` no campo `token.actions.githubusercontent.com:sub`, troque o valor único por uma lista incluindo `gutors/cosmic-post-hub`:

```json
"StringEquals": {
  "token.actions.githubusercontent.com:aud": "sts.amazonaws.com",
  "token.actions.githubusercontent.com:sub": [
    "repo:gutors/astrocabala:ref:refs/heads/main",
    "repo:gutors/cosmic-post-hub:ref:refs/heads/main"
  ]
}
```

3. Salve a Trust Policy.

---

## Passo 2 — Configurar Secrets no GitHub (`gutors/cosmic-post-hub`)

No repositório **https://github.com/gutors/cosmic-post-hub/settings/secrets/actions**, adicione os mesmos 2 secrets do `astrocabala`:
- `AWS_DEPLOY_ROLE_ARN` — ARN da role `github-actions-portal-deploy`
- `EC2_INSTANCE_ID` — ID da sua instância EC2 (`i-...`)

*(Opcional: se sua EC2 não estiver em `sa-east-1`, crie também a Variable `AWS_REGION`.)*

---

## Passo 3 — Criar o Cloudflare Tunnel para o subdomínio

1. Em **Cloudflare Zero Trust → Networks → Tunnels → Create a tunnel → Cloudflared**:
   - Nome: `cosmic-post-hub`
   - Copie o **token** gerado (`CLOUDFLARE_TUNNEL_TOKEN`).
2. Na aba **Public Hostname → Add a public hostname**:
   - **Subdomain:** `post` (ex.: `post.cosmicaventura.com.br`)
   - **Service Type:** `HTTP`
   - **URL:** `app:8080`
3. Salve — a Cloudflare cria o DNS CNAME e o HTTPS automaticamente.

---

## Passo 4 — Setup inicial único na EC2 (`/opt/cosmic-post-hub`)

Conecte na sua EC2 (via SSM Session Manager ou SSH) como usuário `ubuntu`:

### 4.1 Gerar Deploy Key (porque o repositório é privado)
Se a EC2 ainda não tem acesso SSH ao repo `cosmic-post-hub`:

```bash
ssh-keygen -t ed25519 -C "ec2-cosmic-post-hub" -f ~/.ssh/cosmic_post_hub_deploy -N ""
cat ~/.ssh/cosmic_post_hub_deploy.pub
```

Adicione a chave pública exibida em **GitHub → `gutors/cosmic-post-hub` → Settings → Deploy keys → Add deploy key** (somente leitura) e configure o alias no `~/.ssh/config` da EC2:

```bash
cat <<'EOF' >> ~/.ssh/config

Host github-cosmic-post-hub
  HostName github.com
  User git
  IdentityFile ~/.ssh/cosmic_post_hub_deploy
  IdentitiesOnly yes
EOF
chmod 600 ~/.ssh/config
```

### 4.2 Clonar o projeto e criar o `.env`

```bash
sudo mkdir -p /opt/cosmic-post-hub
sudo chown -R ubuntu:ubuntu /opt/cosmic-post-hub
git clone git@github-cosmic-post-hub:gutors/cosmic-post-hub.git /opt/cosmic-post-hub
cd /opt/cosmic-post-hub
cp .env.example .env
```

Gere duas chaves seguras para o `.env`:

```bash
openssl rand -hex 32   # cole em TOKEN_ENCRYPTION_KEY
openssl rand -hex 32   # cole em MEDIA_SIGNING_SECRET
```

Edite o `.env` (`nano /opt/cosmic-post-hub/.env`) preenchendo pelo menos:
- `APP_ENV=production`
- `BASE_URL=https://post.seudominio.com.br`
- `CLOUDFLARE_TUNNEL_TOKEN=<token do Passo 3>`
- `TOKEN_ENCRYPTION_KEY=<64 chars hex>`
- `MEDIA_SIGNING_SECRET=<64 chars hex>`
- `GEMINI_API_KEY=<opcional agora, pode preencher depois>`

### 4.3 Subir a primeira vez

```bash
cd /opt/cosmic-post-hub
docker compose up -d --build
docker compose ps
```

A partir daí, **todo `git push origin main`** roda `go vet` + `go test` no GitHub Actions e atualiza a EC2 automaticamente via AWS SSM!
