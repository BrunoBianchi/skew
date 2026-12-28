# A navegação interna entre builds falha

Acontece em frameworks que buscam no servidor o conteúdo da próxima tela, como Next.js e semelhantes.

## Sinais

- Um clique em um link, depois da troca, gera 404 em `/_next/data/<build>/….json` ou em `/_next/static/…`.
- `Failed to find Server Action`, com um texto dizendo que a requisição pode ser de outro deploy.
- A tela pisca e recarrega inteira: aparece um `document` depois da troca que não existe nos controles. O
  framework percebeu a diferença de versão e se recuperou, mas o que estava digitado se perdeu.

## Por que acontece

Os endereços e identificadores internos pertencem a um build. A página de A pede dados, trechos ou ações do
build dela, e B só conhece os seus.

## Correção

- **Mantenha os arquivos do build anterior** publicados, como em [asset.md](asset.md). Resolve os 404 em
  `/_next/static/`.
- **Next.js:** defina `deploymentId` na configuração, um valor por deploy. As requisições passam a dizer de que
  deploy vieram, e uma navegação entre versões vira um carregamento completo em vez de um erro.
- **Server Actions:** o identificador de uma ação pode mudar a cada build. Para um formulário que costuma ficar
  aberto, prefira uma rota de API com contrato estável. Com mais de um servidor, defina
  `NEXT_SERVER_ACTIONS_ENCRYPTION_KEY`, igual em todos e entre deploys.
- **Guarde o rascunho** (por exemplo em `sessionStorage`) e recupere-o ao carregar. É o que transforma uma
  recarga inesperada em um incômodo, e não em perda.
