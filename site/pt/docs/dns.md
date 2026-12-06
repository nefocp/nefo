---
title: DNS
description: Gerencie pelo painel os registros DNS das suas zonas em Cloudflare, DigitalOcean, Hetzner, Vultr, Akamai (Linode), Amazon Route 53, Porkbun, Namecheap ou Gandi, aponte os nomes de um site para este servidor, acrescente os registros MX, SPF e DMARC do seu provedor de e-mail e limpe o cache do Cloudflare.
---

# DNS

O Nefo não roda um servidor DNS. Ele gerencia os registros dos seus domínios onde o DNS deles está hospedado, pela API do provedor de DNS: ele acrescenta, altera e exclui registros, aponta os nomes de um site para este servidor depois de uma prévia, acrescenta os registros MX, SPF e DMARC do seu provedor de e-mail, valida certificados pelo DNS e limpa o cache do Cloudflare.

Você conecta os seus provedores de DNS em **Configurações** → **Provedores de DNS**. Depois:

- a página **DNS**, no grupo **Hospedagem** do menu à esquerda, lista as zonas de cada conta e os registros delas, acrescenta, altera e exclui registros, e limpa o cache do Cloudflare;
- **Apontar o DNS para cá…**, na aba **Domínios** de um site, aponta os nomes do site para este servidor em um único passo;
- **Configurar e-mail**, na página DNS, acrescenta os registros MX, SPF e DMARC de um provedor de e-mail;
- os certificados wildcard são validados pelas mesmas contas: veja [Certificados SSL](./ssl#wildcard-certificates-through-cloudflare-dns).

O Nefo só conversa com as APIs dos provedores quando você usa um destes recursos, e as credenciais nunca aparecem nos logs nem nas mensagens do painel.

## Provedores de DNS {#dns-providers}

| Provedor | Credenciais | TTL mais curto | Proxy e cache |
|---|---|---|---|
| Cloudflare | **Token de API** | 1 minuto | Sim |
| DigitalOcean | **Token de API** | 1 minuto | Não |
| Hetzner | **Token de API** | 1 minuto | Não |
| Vultr | **Chave de API** | 2 minutos | Não |
| Akamai (Linode) | **Token de API** | 5 minutos | Não |
| Amazon Route 53 | **ID da chave de acesso** e **Chave de acesso secreta** | 1 minuto | Não |
| Porkbun | **Chave de API** e **Chave de API secreta** | 10 minutos | Não |
| Namecheap | **Usuário da API**, **Chave de API** e **IP do cliente** | 1 minuto | Não |
| Gandi | **Token de API** | 5 minutos | Não |

::: tip Como os provedores foram testados
O Cloudflare funciona como nas versões anteriores do Nefo. Os outros oito provedores são novos: eles foram feitos a partir da documentação de API publicada por cada provedor e testados com servidores de teste que respondem como essa documentação diz, não com contas reais. Se um provedor responder de um jeito que o Nefo não espera, a mensagem cita a própria resposta do provedor.
:::

### Acrescentar uma conta {#add-an-account}

1. Abra **Configurações** e depois a aba **Provedores de DNS**.
2. Clique em **Adicionar um provedor** e escolha o provedor. A janela diz onde criar as credenciais e de quais permissões elas precisam, com um link para a página do provedor.
3. Opcional: informe um **Rótulo (opcional)**, como `Shop`, para diferenciar duas contas do mesmo provedor.
4. Cole as credenciais e clique em **Verificar e salvar**.

O Nefo pergunta ao provedor se as credenciais funcionam antes de salvá-las. Os valores secretos nunca mais são exibidos: a lista mostra só os últimos caracteres deles, e as [chaves de API](./api) do próprio painel com acesso somente leitura não veem credencial nenhuma. Para alterar uma conta, clique no lápis: mude o rótulo dela, ou marque **Substituir as credenciais**. **Verificar** lista as zonas que a conta enxerga. Remover uma conta só faz o Nefo esquecê-la; nada muda no provedor.

Você pode salvar até 20 contas, do mesmo provedor ou de provedores diferentes. Cada domínio usa a conta cuja zona o contém: para `shop.example.com`, uma zona `shop.example.com` em uma conta ganha de `example.com` em outra. Quando duas contas têm a mesma zona, os certificados validados pelo DNS e **Apontar o DNS para cá…** usam a conta em que a zona está ativa e, entre essas, a que foi salva primeiro (mais acima na lista). A página DNS então avisa acima da zona qual é essa conta, e **Verificar** também cita essas zonas. Se os servidores de nomes do domínio forem os da outra conta, exclua a cópia antiga da zona no provedor dela, ou remova essa conta aqui.

::: tip Atualizando a partir do Nefo 0.26 ou anterior
O token de API do Cloudflare que você salvou em **Configurações** → **Cloudflare** vira a primeira conta em **Provedores de DNS** quando você atualiza. Não há nada a fazer: a página DNS, **Apontar o DNS para cá…** e as renovações dos certificados validados pelo DNS continuam funcionando como antes.
:::

### Cloudflare {#the-api-token}

Um único token de API serve para tudo. Ele precisa destas permissões, para as zonas (domínios) que você usa neste servidor:

| Permissão | Para que serve |
|---|---|
| Zone → DNS → Edit | Listar, acrescentar, alterar e excluir registros, **Apontar o DNS para cá…** e a validação de certificados por DNS. |
| Zone → Zone → Read | Listar as zonas com o status e o plano delas. Sem ela, a lista de zonas pode ficar vazia, ou o Cloudflare se recusa a listar as zonas. |
| Zone → Cache Purge → Purge | **Limpar o cache** na página DNS. |

1. No painel do Cloudflare, abra **My Profile → API Tokens → Create Token** (meu perfil → tokens de API → criar token).
2. Comece pelo modelo **Edit zone DNS**. Ele dá Zone → DNS → Edit.
3. Clique em **+ Add more** (adicionar mais) e acrescente Zone → Zone → Read e Zone → Cache Purge → Purge.
4. Em **Zone Resources** (recursos de zona), inclua as zonas que você usa aqui, ou todas as zonas da conta.
5. Crie o token, copie-o e salve-o no Nefo: **Configurações** → **Provedores de DNS** → **Adicionar um provedor** → **Cloudflare** → **Verificar e salvar**.

Quando falta uma permissão ao token, o Nefo diz qual, por exemplo: "O Cloudflare recusou: falta ao token de API a permissão Zone → DNS → Edit para esta zona." Edite o token no Cloudflare (**My Profile → API Tokens**, depois **Edit** ao lado do token), acrescente a permissão para a zona e salve. Editar um token mantém o valor dele, por isso não há nada a mudar no Nefo. Se você excluiu ou trocou (roll) o token, salve o novo com **Substituir as credenciais**.

### DigitalOcean {#digitalocean}

Na DigitalOcean, abra **API → Tokens → Generate New Token**. Dê ao token **Full Access** (acesso total), ou os escopos personalizados `domain:create`, `domain:read`, `domain:update` e `domain:delete`. Os domínios precisam estar adicionados em **Networking → Domains**.

### Hetzner {#hetzner}

O DNS da Hetzner passou para o Hetzner Console. Abra o projeto que contém as suas zonas DNS, vá em **Security → API tokens** e crie um token com a permissão **Read & Write** (leitura e escrita). Os tokens do antigo DNS Console (`dns.hetzner.com`) não funcionam mais. Só as zonas primárias são listadas.

### Vultr {#vultr}

Na Vultr, abra **Account → API**, ative a API e copie a chave. Se **Access Control** (controle de acesso) listar endereços, acrescente o endereço IP público deste servidor, senão a Vultr recusa com "Unauthorized IP address" (endereço IP não autorizado). A chave de um subusuário precisa da permissão DNS.

### Akamai (Linode) {#akamai-linode}

No Akamai Cloud Manager, abra **Profile → API Tokens → Create a Personal Access Token** e defina **Domains** como **Read/Write**. Só os domínios primários (master) são listados: os domínios secundários são cópias dos de outro servidor.

### Amazon Route 53 {#amazon-route-53}

Crie um usuário do IAM com uma chave de acesso e permita a ele estas ações:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    { "Effect": "Allow", "Action": ["route53:ListHostedZones", "route53:ListResourceRecordSets"], "Resource": "*" },
    { "Effect": "Allow", "Action": "route53:ChangeResourceRecordSets", "Resource": "arn:aws:route53:::hostedzone/*" }
  ]
}
```

Para limitar as alterações a algumas zonas, troque `hostedzone/*` pelos IDs delas. As zonas hospedadas privadas não são listadas. Os registros de alias e os registros com uma política de roteamento (ponderada, por latência, failover…) são listados, mas não são alterados: use o console da AWS para eles.

### Porkbun {#porkbun}

Crie uma chave de API na Porkbun em **Account → API Access**. Depois ative **API ACCESS** em cada domínio (**Domain Management** → o domínio → **Details**), ou inclua todos os domínios (opt in). Um domínio sem acesso à API aparece com "API access off", e os registros dele não podem ser lidos. Se a chave for restrita, permita o endereço IP deste servidor, os domínios e as permissões de leitura e de DNS.

### Namecheap {#namecheap}

A API da Namecheap tem condições:

- ative o acesso à API em **Profile → Tools → Namecheap API Access**. A Namecheap só o libera para contas com pelo menos 20 domínios, um saldo de pelo menos 50 USD ou 50 USD gastos nos últimos 2 anos;
- ponha lá o endereço IPv4 público deste servidor na lista de IPs permitidos (whitelist) e informe o mesmo endereço em **IP do cliente**. Endereços IPv6 não são aceitos;
- os domínios precisam usar o DNS da própria Namecheap (BasicDNS ou PremiumDNS).

A API da Namecheap só lê e grava a lista inteira de hosts de um domínio de uma vez, por isso cada alteração envia a lista inteira de volta. Faça as alterações no painel da Namecheap ou no Nefo, não nos dois ao mesmo tempo.

### Gandi {#gandi}

Na Gandi, abra **Organizations** → a organização dona dos domínios → **Personal Access Tokens** e crie um token com a permissão "Manage domain name technical configurations". Os domínios precisam usar o Gandi LiveDNS. Os tokens expiram depois de 7 dias a 1 ano: salve um novo com **Substituir as credenciais** antes disso.

## A página DNS {#the-dns-page}

A página mostra uma zona por vez. Com várias zonas, escolha uma na lista do topo, agrupada por conta. Ao lado dela aparecem o provedor e a conta, o status da zona (**Ativa**, ou um status como **Pendente** enquanto os servidores de nomes do domínio ainda não são os do provedor) e, no Cloudflare, o plano dela. Quando as zonas de uma conta não podem ser listadas, por exemplo porque o token dela foi excluído, a página avisa isso acima da zona e continua mostrando as zonas das outras contas.

A tabela lista os registros da zona: **Tipo**, **Nome** (`@` é a própria zona, `www` é `www.example.com`), **Conteúdo**, **Proxy** (só nas zonas do Cloudflare) e **TTL**. Filtre por tipo, ou pesquise nos nomes e no conteúdo. Uma zona com mais de 5.000 registros mostra os primeiros 5.000; use o painel do provedor para os outros.

O Nefo pode acrescentar e alterar registros A, AAAA, CNAME, TXT, MX e CAA. Outros tipos, como NS ou SRV, aparecem com "em Cloudflare" (ou o nome do provedor da zona): altere-os no painel do provedor.

### Acrescentar ou alterar um registro {#add-or-change-a-record}

Clique em **Adicionar registro**, ou em **Editar** na linha de um registro. O tipo de um registro não pode mudar: exclua-o e acrescente um novo. O Nefo confere o registro antes de enviá-lo ao provedor:

| Tipo | O que informar |
|---|---|
| A | Um endereço IPv4, como `203.0.113.10`. |
| AAAA | Um endereço IPv6, como `2001:db8::10`. |
| CNAME | O nome do host do qual este nome é um alias, como `example.com`. Ele não pode apontar para o próprio nome. |
| TXT | Uma linha de texto, com até 2.048 caracteres: texto simples, que é dividido em strings de 255 caracteres, ou `"quoted strings"` de até 255 caracteres cada. Coloque aspas no valor inteiro ou em nenhuma parte dele. |
| MX | O nome do host do servidor de e-mail, como `mail.example.com`, e uma **Prioridade** de 0 a 65535 (a menor é tentada primeiro). |
| CAA | Uma **Tag**: `issue` ou `issuewild` com o domínio de uma CA, como `letsencrypt.org` (`;` não permite nenhuma CA), ou `iodef` com um endereço `mailto:` ou `https://`. As **Flags** são 0, ou 128 para crítico. |

O **TTL** é **Automático** ou um tempo fixo que vai do TTL mais curto do provedor (veja [Provedores de DNS](#dns-providers)) até 1 dia. **Automático** é o padrão do próprio Cloudflare, Hetzner, Akamai ou Porkbun; nos outros provedores, é um TTL fixo mostrado ao lado, como "Automático (30 min)".

Alguns provedores guardam os registros de um mesmo nome e tipo como um único conjunto (Route 53, Hetzner, Gandi). O Nefo mesmo assim mostra cada valor em uma linha própria, e alterar um valor deixa os outros do conjunto como estão.

### Com proxy ou somente DNS {#proxied-or-dns-only}

No Cloudflare, os registros A, AAAA e CNAME podem ficar **Com proxy** (a nuvem laranja do Cloudflare): os visitantes então chegam ao Cloudflare, que repassa as requisições web para o endereço e o esconde. Os registros com proxy sempre têm o TTL automático. **Somente DNS** (nuvem cinza) responde com o próprio endereço. Os outros tipos de registro são sempre somente DNS. Os outros provedores não têm proxy, então os registros deles são sempre somente DNS, e a coluna **Proxy** e a opção de proxy não aparecem nas zonas deles.

O proxy do Cloudflare só repassa HTTP e HTTPS nas portas 80 e 443 (e em algumas outras). Mantenha todo o resto como somente DNS: o SSH, o e-mail e o painel.

::: warning Mantenha o nome do painel como somente DNS
Se você abre o painel por um nome como `panel.example.com`, mantenha esse registro como **Somente DNS**. O proxy do Cloudflare não repassa a porta do painel, por isso, com a nuvem laranja, o painel deixa de abrir por esse nome. A página DNS e **Apontar o DNS para cá…** avisam quando o registro está com proxy.
:::

## Apontar um site para este servidor {#point-a-website-to-this-server}

1. Abra **Sites** e depois a aba **Domínios** do site.
2. Em **DNS no seu provedor de DNS**, clique em **Apontar o DNS para cá…**.
3. Confira os endereços e as escolhas:
   - **Endereço IPv4 público deste servidor**, lido das interfaces de rede do servidor;
   - **Publicar também um endereço IPv6 (AAAA)**, marcado quando o servidor tem um endereço IPv6 público;
   - **Com proxy pelo Cloudflare (nuvem laranja)**, exibido quando um nome está em uma zona do Cloudflare.
4. Leia a prévia: para cada nome e tipo, o registro **Agora** e **Depois**, marcado como **novo**, **alterado**, **removido** ou **sem alteração**. Quando os nomes estão em zonas de várias contas, cada nome mostra a conta dele.
5. Clique em **Aplicar**.

O Nefo só altera os registros dos nomes do site, o domínio e os nomes de domínio extras; os registros de outros nomes nunca são tocados. Os registros de cada nome mudam na conta cuja zona o contém. Para cada nome:

- um registro A aponta para este servidor: um registro A existente é atualizado, ou um novo é criado, e os outros registros A do nome são removidos;
- com IPv6, o mesmo acontece com os registros AAAA dele. Sem IPv6, os registros AAAA que apontam para outro servidor são removidos, já que os visitantes IPv6 e o Let's Encrypt chegariam a esse outro servidor;
- um registro CNAME é substituído pelo registro A, a menos que ele aponte para outro nome do site (`www` → `example.com` fica como está);
- os nomes que não estão em nenhuma zona das suas contas ficam como estão, e a prévia os lista.

Quando você clica em **Aplicar**, o Nefo calcula as alterações de novo. Se os registros mudaram no provedor desde a prévia, nada é alterado e o Nefo mostra a nova prévia: "Os registros no provedor de DNS mudaram desde a prévia."

Se o servidor está atrás de NAT e só tem um endereço IPv4 privado, o Nefo diz "Nenhum endereço IPv4 público foi encontrado nas interfaces de rede deste servidor". Digite o endereço público que chega ao servidor. O Nefo não pergunta isso a nenhum serviço de fora.

### Let's Encrypt atrás da nuvem laranja {#let-s-encrypt-behind-the-orange-cloud}

O Let's Encrypt confere um site por HTTP simples. Com o proxy ativado, a configuração **Always Use HTTPS** (sempre usar HTTPS) do Cloudflare (**SSL/TLS → Edge Certificates**) responde a essa verificação com um redirecionamento antes de ela chegar ao servidor, e o certificado falha. Você pode:

- desativar o **Always Use HTTPS** no Cloudflare e ativar [Redirecionar HTTP para HTTPS](./ssl#redirect-http-to-https) no Nefo; ou
- marcar **Validar pelo DNS** na aba **SSL / HTTPS** do site e deixar as configurações do Cloudflare como estão.

Quando o site tiver um certificado, defina o modo de criptografia **SSL/TLS** do Cloudflare como **Full (strict)** (completo, estrito). Com **Flexible** (flexível), o Cloudflare chega ao servidor por HTTP, e **Redirecionar HTTP para HTTPS** o manda de volta para HTTPS, em um loop.

## Como configuro os registros DNS do meu e-mail? {#set-up-email-records}

O Nefo não hospeda caixas de correio (veja [E-mail e alertas](./mail-alerts)). Se o seu e-mail está hospedado no Google Workspace, no Microsoft 365, no Zoho Mail ou em outro provedor, ou é encaminhado pelo Cloudflare Email Routing, o Nefo pode acrescentar os registros DNS de que o provedor precisa, em qualquer um dos provedores de DNS acima:

| Registro | O que faz |
|---|---|
| MX | Diz quais servidores recebem e-mail para o domínio. |
| SPF (um registro TXT) | Diz quais servidores podem enviar e-mail pelo domínio. |
| DMARC (um registro TXT em `_dmarc`) | Diz aos servidores que recebem o que fazer com os e-mails que falham nas verificações de SPF e DKIM, e para onde enviar relatórios. |
| DKIM (um registro TXT ou CNAME) | Publica a chave com que o seu provedor assina os e-mails. |

Nada muda até você ver a lista de alterações e aplicá-la.

1. Abra **DNS** e escolha a zona.
2. Clique em **Configurar e-mail**.
3. Em **Provedor de e-mail**, escolha **Google Workspace**, **Microsoft 365**, **Zoho Mail**, **Cloudflare Email Routing** ou **Outro provedor**. O **Cloudflare Email Routing** só é oferecido para zonas no Cloudflare.
4. Opcional: em **Domínio de e-mail**, informe um nome da zona, como `mail` para `mail.example.com`. Deixe vazio para a própria zona.
5. Opcional: informe um **Endereço para relatórios DMARC (opcional)**, e cole o registro DKIM se você já o tiver (veja abaixo).
6. Clique em **Mostrar as alterações**. A tabela lista cada registro com o valor **Agora** e **Depois** e o que acontece com ele: novo, alterado, removido, sem alteração ou outro provedor.
7. Clique no botão de aplicar, como **Aplicar 4 alterações**.

Se você mudar um campo depois da prévia, clique em **Ver a prévia de novo** antes de aplicar. Se os registros no provedor de DNS mudaram nesse meio-tempo, o Nefo recusa e mostra a nova prévia.

### O que cada provedor recebe {#what-each-provider-gets}

| Provedor | Registros MX | Include do SPF |
|---|---|---|
| **Google Workspace** | `smtp.google.com`, prioridade 1 | `include:_spf.google.com` |
| **Microsoft 365** | `example-com.mail.protection.outlook.com` (o seu domínio com hifens no lugar dos pontos), prioridade 0 | `include:spf.protection.outlook.com` |
| **Zoho Mail** | `mx.zoho.com` (10), `mx2.zoho.com` (20), `mx3.zoho.com` (50), com o domínio do **Data center da Zoho** escolhido: zoho.com, zoho.eu, zoho.in ou zoho.com.au | `include:zohomail.com`, ou `zohomail.eu`, `zohomail.in`, `zohomail.com.au` |
| **Cloudflare Email Routing** | `route1.mx.cloudflare.net`, `route2.mx.cloudflare.net`, `route3.mx.cloudflare.net` | `include:_spf.mx.cloudflare.net` |
| **Outro provedor** | Os servidores que você informar em **Servidores de e-mail (MX)**, até 5, cada um com uma prioridade | O domínio em **Include do SPF (opcional)** e os endereços em **Endereços de envio (opcional)**; sem nenhum dos dois, `mx` |

Alguns detalhes:

- **Google Workspace**: se a zona já tem os registros MX mais antigos do Google (`aspmx.l.google.com` e os outros), o Nefo os mantém e não acrescenta nada.
- **Microsoft 365**: a Microsoft dá a cada domínio o seu próprio host MX. Compare o valor da prévia com o que o Microsoft 365 admin center mostra para o domínio. Se for diferente, escolha **Outro provedor** e informe-o. Um registro MX que já aponta para o Microsoft 365 é mantido como está.
- **Zoho Mail**: escolha o data center em cujo endereço você faz login. Para outro data center da Zoho, escolha **Outro provedor** e informe os valores que a Zoho mostra.
- **Cloudflare Email Routing**: o e-mail só chega depois que você ativa o Email Routing para a zona no painel do Cloudflare e acrescenta lá um endereço de destino. Os registros de roteamento do Cloudflare que já existem mantêm as prioridades que o Cloudflare deu a eles.

### SPF: sempre um único registro {#spf-always-one-record}

Um domínio precisa ter exatamente um registro SPF; dois fazem a verificação SPF falhar. O Nefo nunca acrescenta um segundo:

- Se a zona tem um registro SPF, o Nefo mantém tudo o que há nele, acrescenta o include do provedor e mantém o final dele (`-all`, `~all` ou `?all`). Um registro sem final recebe `~all`.
- Se a zona tem vários registros SPF, o Nefo os mescla em um só: ele altera o primeiro e remove os outros.
- Se você configurou um relay SMTP em **Configurações** → **E-mail**, o registro SPF também permite o provedor do relay (por exemplo `include:sendgrid.net` para o SendGrid, `include:mailgun.org` para o Mailgun, `include:amazonses.com` para o Amazon SES), para que os e-mails que os seus sites enviam passem na verificação. A prévia avisa isso.
- Um registro SPF que precisa de mais de 10 consultas DNS (`include`, `a`, `mx`, `ptr`, `exists`, `redirect`) falha em muitos servidores que recebem. A prévia avisa; remova os includes que você não usa mais.

### Registros MX de outro provedor {#mx-records-of-another-provider}

Os registros MX que apontam para outro provedor ficam marcados como "outro provedor". Os e-mails iriam para os dois provedores, por isso eles precisam sair: marque **Substituir os registros MX existentes** para removê-los. O Nefo se recusa a aplicar as alterações até você fazer isso, ou até você mesmo remover esses registros.

::: warning
Os e-mails deixam de chegar ao provedor antigo assim que os registros MX dele são removidos. Leve antes as suas caixas de correio.
:::

### DMARC {#dmarc}

O Nefo acrescenta `v=DMARC1; p=none` em `_dmarc`, com `rua=mailto:` e o seu endereço quando você informa um **Endereço para relatórios DMARC (opcional)**. Com `p=none`, nenhum e-mail é rejeitado: os servidores que recebem só enviam relatórios. Quando os relatórios mostrarem que todos os seus e-mails passam, você pode deixar a política mais rígida (`p=quarantine`, depois `p=reject`) editando o registro na página DNS.

Se a zona já tem um registro DMARC, o Nefo o deixa como está.

### DKIM {#dkim}

O provedor de e-mail cria a chave DKIM, por isso o Nefo não consegue criá-la. Em **Assinatura DKIM**, a janela diz onde encontrá-la no seu provedor:

- **Google Workspace**: no Google Admin console, abra Apps → Google Workspace → Gmail → Authenticate email e gere um novo registro. O nome dele é `google._domainkey` e o tipo, TXT.
- **Microsoft 365**: no portal do Microsoft Defender, abra as configurações de DKIM do domínio. A Microsoft dá dois registros CNAME, `selector1._domainkey` e `selector2._domainkey`; a janela tem uma linha para cada um.
- **Zoho Mail**: no Zoho Mail Admin Console, abra as configurações de DKIM do domínio e acrescente um seletor. Informe o nome do seletor seguido de `._domainkey` e o valor TXT.
- **Cloudflare Email Routing** não precisa de registro DKIM aqui: o Cloudflare acrescenta o que precisa quando você ativa o Email Routing.
- **Outro provedor**: peça ao provedor o registro DKIM dele.

Cole o **Nome do registro** e o **Valor**, escolha o **Tipo** (TXT ou CNAME) e veja a prévia. Um nome como `google._domainkey` fica sob o domínio de e-mail; um nome completo também é aceito. Um registro DKIM com o mesmo nome é substituído. Deixe o valor vazio para acrescentar o registro DKIM depois: rode **Configurar e-mail** de novo, com o mesmo provedor, quando você o tiver. Depois termine a configuração no provedor (Google: **Start authentication**, iniciar autenticação; Microsoft e Zoho: ative ou verifique o DKIM).

Rodar **Configurar e-mail** de novo é seguro: os registros que já estão certos aparecem como "sem alteração".

Cada registro que o Nefo acrescenta, altera ou remove é gravado no log de atividades, como as outras alterações de DNS.

## Limpar o cache do Cloudflare {#purge-cloudflare-s-cache}

Com o proxy ativado, o Cloudflare guarda cópias dos seus arquivos. Depois de alterá-los, clique em **Limpar o cache** na página DNS (só nas zonas do Cloudflare):

- **Tudo** esvazia o cache do Cloudflare para a zona inteira. O Cloudflare então busca todos os arquivos no servidor de novo, por isso os sites podem ficar mais lentos por alguns minutos;
- **Estas URLs** limpa até 30 endereços da zona de cada vez, um por linha, como `https://example.com/style.css`.

Este é o cache do Cloudflare, não o [cache de página](./websites#page-cache) do próprio site neste servidor.

## Log de atividades {#activity-log}

Cada alteração fica registrada no log de atividades (**Conta** → **Atividade recente**): "Registro DNS adicionado", "Registro DNS alterado", "Registro DNS excluído" e "Cache do Cloudflare limpo", com o tipo, o nome e o conteúdo do registro. **Apontar o DNS para cá…** registra cada registro que altera. Acrescentar, alterar e remover uma conta em **Provedores de DNS** também fica registrado ("Conta de provedor de DNS adicionada"), com o provedor e o rótulo, nunca as credenciais.

## O que isso custa {#what-it-costs}

Nada roda em segundo plano para o DNS: nenhum daemon, nenhuma memória usada enquanto você não o usa. O painel só envia requisições a um provedor quando você abre a página DNS, vê a prévia ou aplica alterações, verifica uma conta ou obtém um certificado pelo DNS. As credenciais ficam guardadas no banco de dados do painel, que só o root pode ler.

## Mensagens {#messages}

| Mensagem | O que fazer |
|---|---|
| `Nenhum provedor de DNS está conectado.` | Acrescente uma conta em **Configurações** → **Provedores de DNS**. |
| `O Cloudflare recusou: falta ao token de API a permissão …` | Acrescente ao token a permissão que ela cita: veja [Cloudflare](#the-api-token). |
| `O Cloudflare não aceitou este token.` | O token está errado, expirou ou foi excluído. Crie um novo. |
| `O provedor de DNS não aceitou as credenciais (…)` | As credenciais estão erradas, expiraram ou foram excluídas. Crie novas e use **Substituir as credenciais**. |
| `O provedor de DNS recusou (…): falta uma permissão às credenciais.` | Dê às credenciais as permissões da seção do provedor acima, e o domínio se elas forem limitadas a alguns domínios, ou crie novas. |
| `O provedor de DNS recusa requisições do endereço IP deste servidor (…)` | Permita o endereço IP público deste servidor para a API no provedor: no **Access Control** da Vultr, nas restrições da chave da Porkbun ou na whitelist da Namecheap. |
| `A Namecheap não aceitou o usuário e a chave da API (…)` | Confira os dois, e se o acesso à API está ativado: veja [Namecheap](#namecheap). |
| `Nenhum destes nomes está em uma zona das suas contas de provedores de DNS` | Acrescente a conta que hospeda o domínio, ou (no Cloudflare) a zona aos **Zone Resources** do token, ou crie os registros onde o DNS do domínio está hospedado. |
| `Cloudflare ainda não responde por example.com (pending).` | Troque os servidores de nomes do domínio, no seu registrador, pelos dois que o provedor mostra. |
| `O acesso à API da Porkbun está desativado …` | Ative **API ACCESS** para o domínio na Porkbun, ou inclua todos os domínios (opt in). |
| `example.com também está em …` | A zona está em duas contas: veja [Acrescentar uma conta](#add-an-account). |
| `Este provedor de DNS aceita um TTL de pelo menos … segundos.` | Escolha um TTL mais longo, ou **Automático**. |
| `O Cloudflare recusou: …` ou `O provedor de DNS respondeu com um erro: …` | A própria mensagem do provedor, por exemplo quando um CNAME e um registro A teriam o mesmo nome. |
