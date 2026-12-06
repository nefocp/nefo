---
title: E-mail e alertas
description: Deixe os seus sites enviarem e-mail por um provedor SMTP, e receba alertas por Telegram, e-mail, Discord, Slack ou um webhook quando o servidor precisa de atenção, alguém faz login ou um domínio está prestes a vencer, além de um relatório diário.
---

# E-mail e alertas

O Nefo não tem servidor de e-mail. Os sites enviam e-mail pelo Postfix, como um relay só de envio para o seu provedor SMTP (Gmail, SendGrid, Amazon SES e outros). Os alertas chegam até você por Telegram, e-mail, Discord, Slack ou um webhook assinado quando a CPU, a memória ou o disco estão altos, um serviço para, um backup falha, um site cai, alguém faz login ou um domínio está prestes a vencer. Um breve relatório diário pode chegar pelo mesmo caminho.

Esta página trata das duas coisas: enviar e-mail a partir dos sites, e os alertas. Para configurar os registros DNS de um provedor de e-mail (MX, SPF, DMARC), veja [DNS](./dns#set-up-email-records).

## Sem servidor de e-mail, de propósito {#no-mail-server-by-design}

O Nefo não hospeda caixas de correio e não recebe e-mail. Um servidor de e-mail completo custa memória e precisa de cuidado constante, o que não combina com uma VPS pequena. Mantenha as suas caixas de correio em um provedor de e-mail.

Para o e-mail de saída, o Nefo instala o Postfix como um relay só de envio. Ele escuta só neste servidor e repassa cada mensagem para o seu provedor (Gmail, SendGrid, Amazon SES e outros), com login na conta que você informar.

## Enviar e-mail a partir dos sites {#send-e-mail-from-websites}

Com o relay configurado, a função `mail()` do PHP funciona, porque o Postfix fornece o `/usr/sbin/sendmail`, que o PHP usa. Formulários de contato, redefinições de senha e avisos do WordPress passam a enviar e-mail sem nenhum plugin. Sem o relay, os sites não conseguem enviar e-mail.

### Configurar o relay {#set-up-the-relay}

1. Vá até **Configurações** → **E-mail**.
2. Escolha o seu **Provedor**. O painel preenche o **Servidor SMTP**, a **Porta** e a **Criptografia** para ele.
3. Informe o **Nome de usuário** e a **Senha** da sua conta no provedor. A dica embaixo de **Provedor** diz o que esse provedor espera.
4. Se quiser, preencha **Enviar tudo como (opcional)**, como `noreply@example.com`.
5. Na primeira vez, selecione **Instalar e salvar**: o painel instala o Postfix e o configura. Depois, o botão passa a ser **Salvar**.

A configuração roda em segundo plano, com um log ao vivo. Quando ela terminar, envie uma mensagem de teste (veja abaixo).

| Provedor | Servidor SMTP | Nome de usuário e senha |
|---|---|---|
| Gmail / Google Workspace | `smtp.gmail.com` | O seu endereço do Gmail, e uma senha de app (Conta do Google → Segurança → Verificação em duas etapas → Senhas de app), não a sua senha normal |
| Microsoft 365 / Outlook | `smtp.office365.com` | O seu endereço do Microsoft 365. O envio por SMTP precisa estar permitido para a caixa de correio |
| SendGrid | `smtp.sendgrid.net` | `apikey` (preenchido para você) e uma chave de API do SendGrid com a permissão Mail Send. Envie a partir de um remetente verificado |
| Mailgun | `smtp.mailgun.org` | As credenciais SMTP do seu domínio no Mailgun |
| Amazon SES | `email-smtp.us-east-1.amazonaws.com` | As suas credenciais SMTP do SES. Troque o servidor pelo endpoint da sua região, e envie a partir de um endereço ou domínio verificado |
| Brevo | `smtp-relay.brevo.com` | O seu login SMTP e a sua chave SMTP do Brevo |
| Outro servidor SMTP | O servidor do seu provedor | Porta 587 com STARTTLS, ou 465 com SSL/TLS. A porta 25 é bloqueada pela maioria dos provedores de nuvem |

Todas as predefinições usam a porta 587 com STARTTLS.

### Campos e regras {#fields-and-rules}

| Campo | O que informar |
|---|---|
| **Servidor SMTP** | O nome do host do provedor, ou um endereço IP |
| **Porta** | De 1 a 65535, geralmente 587 ou 465 |
| **Criptografia** | **STARTTLS** (porta 587), **SSL/TLS** (porta 465) ou **Nenhuma (só este servidor)** |
| **Nome de usuário**, **Senha** | Os dois ou nenhum, sem espaços. Deixe a **Senha** vazia para manter a que está salva |
| **Enviar tudo como (opcional)** | Um endereço de e-mail que substitui o remetente de cada mensagem |

- **Nenhuma (só este servidor)** só é aceita para um relay no próprio servidor (`localhost`, `127.0.0.1` ou `::1`). Sem criptografia, a senha atravessaria a internet em texto claro.
- Com STARTTLS ou SSL/TLS, o Postfix se recusa a enviar se a conexão não puder ser criptografada.
- Use **Enviar tudo como (opcional)** quando o seu provedor só aceita endereços de remetente verificados. Ele substitui o remetente de cada mensagem de cada site.
- A senha do provedor fica guardada em `/etc/postfix/sasl_passwd`, que só o root pode ler. Os sites nunca a veem.

### Enviar uma mensagem de teste {#send-a-test-message}

1. Embaixo do formulário, informe um endereço em **Enviar uma mensagem de teste para…**.
2. Selecione **Enviar teste**.

O painel acompanha a mensagem no log de e-mail e espera até um minuto pela resposta do provedor. O resultado diz se a mensagem foi enviada, se ainda não foi entregue (o Postfix continua tentando) ou se foi recusada pelo provedor, seguido da resposta do provedor. Se o provedor não responder em um minuto, a mensagem fica na fila e o Postfix continua tentando.

### Conferir o relay {#check-the-relay}

No topo do cartão:

- **Retransmitindo por …** significa que o Postfix roda e usa o seu provedor. **O Postfix não está rodando** significa que ele está parado.
- **… mensagens aguardando** conta as mensagens que ainda estão na fila. O Postfix continua tentando enviar uma mensagem por até 2 dias.
- **Último problema de entrega:** mostra o motivo mais recente pelo qual uma mensagem não pôde ser entregue, como o provedor o informou.

### Remover o relay {#remove-the-relay}

Selecione **Remover** e confirme. O painel desinstala o Postfix e esquece as configurações. Os sites não conseguem mais enviar e-mail.

## Alertas {#alerts}

Os alertas enviam uma mensagem para você por Telegram, e-mail, Discord, Slack ou o seu próprio webhook, quando o servidor precisa de atenção. Vá até **Configurações** → **Alertas**. Todos os canais são opcionais: configure quantos quiser, e cada alerta vai para todos eles ao mesmo tempo. Um canal que falha não impede os outros.

O painel verifica o servidor a cada minuto. Cada problema é avisado uma vez, de novo a cada 6 horas enquanto durar, e mais uma vez quando for resolvido. Cada mensagem começa com o nome do servidor entre colchetes. Os alertas por e-mail têm o assunto "Server alert:" (alerta do servidor) seguido do nome do servidor.

### O que envia um alerta {#what-sends-an-alert}

| Alerta | Enviado quando | Padrão |
|---|---|---|
| **CPU acima de (%)** | o uso de CPU na média de 5 minutos atinge o limite | 90 |
| **Memória acima de (%)** | o uso de memória atinge o limite | 90 |
| **Disco acima de (%)** | o disco (`/`) está cheio nessa proporção | 90 |
| **Um serviço para (Nginx, PHP, MariaDB…)** | um serviço que inicia com o sistema não está rodando | ativado |
| **Um backup, uma restauração ou uma renovação de certificado falha** | um backup, uma restauração, a renovação do certificado de um site ou a renovação do certificado do painel falha | ativado |
| Monitoramento de sites (a aba **Monitoramento** de cada site) | um site monitorado cai (2 verificações malsucedidas seguidas), volta ao ar, ou serve um certificado que termina em menos de 14 dias | desativado |
| **Logins SSH** | alguém faz login por SSH: todas as vezes, ou só de um endereço novo | **Nenhum alerta** |
| **Tentativas SSH malsucedidas em 10 minutos** | esse número de logins SSH falhou em 10 minutos | 0 (desativado) |
| **Logins no painel** | alguém faz login no painel: todas as vezes, ou só de um endereço novo | **Nenhum alerta** |
| **Avisar quando a verificação diária encontrar um novo problema** (na página **Verificação de segurança**) | a [verificação de segurança](./security-check) diária encontra um novo problema crítico ou aviso | desativado |
| **Avisar quando arquivos PHP mudarem** (a aba **Bloqueio de arquivos** de um site) | a verificação diária de um site bloqueado encontra arquivos PHP alterados, acrescentados ou removidos (veja [Bloqueio de arquivos](./website-protection#alerts-when-php-files-change)) | desativado |
| **Avisar 30, 14, 7 e 1 dia antes de o domínio de um site vencer** (em **Vencimento de domínios**) | o domínio de um site vence em 30, 14, 7 ou 1 dia, ou já venceu (veja [Alertas de vencimento de domínios](#domain-expiry)) | desativado |

- Defina um limite como 0 para desativá-lo. Os outros limites precisam estar entre 10 e 100.
- Os serviços vigiados são o servidor web (Nginx, Apache ou OpenLiteSpeed), o PHP-FPM, o MariaDB ou o MySQL, o PostgreSQL, o Redis, o Memcached e o fail2ban, quando instalados.
- Nada é verificado até que pelo menos um canal esteja configurado.
- O monitoramento de sites é ativado em cada site, e as verificações dele rodam mesmo sem canal: a aba **Monitoramento** mostra os resultados. Os alertas de site fora do ar se repetem a cada 6 horas, como os outros. Veja [Sites](./websites#monitoring).

### Principais processos nos alertas de CPU e memória {#top-processes}

Um alerta de CPU ou de memória termina com os 5 processos que mais usam CPU ou memória no momento em que o alerta é enviado: o nome do programa, o usuário dele, o ID do processo e a parcela de uso. Por exemplo:

```
[server1] ⚠️ CPU usage has been 97% on average for 5 minutes.
Top processes by CPU:
- php-fpm8.3 (shop, PID 4121): 61% CPU
- mariadbd (mysql, PID 812): 22% CPU
- nginx (www-data, PID 950): 4% CPU
- node (app, PID 3307): 2% CPU
- fail2ban-server (root, PID 640): 1% CPU
```

Para a memória, cada linha mostra a memória em MB e a parcela de uso, como `412 MB, 21%`. Só o nome do programa é enviado, nunca a linha de comando dele, que pode conter senhas. A lista só é lida quando um alerta sai (em meio segundo); o painel não registra os processos entre um alerta e outro. Os alertas resolvidos não têm lista.

### Alertas de login {#sign-in-alerts}

Receba uma mensagem quando alguém fizer login no servidor por SSH ou no painel, para que um login que não foi você não passe despercebido.

1. Vá até **Configurações** → **Alertas** e configure pelo menos um canal.
2. Em **Logins**, escolha para **Logins SSH** e **Logins no painel**:
   - **Nenhum alerta**;
   - **Todo login**;
   - **Só de um endereço novo**: um login de um endereço de onde a conta não fez login nos últimos 180 dias.
3. Opcional: em **Tentativas SSH malsucedidas em 10 minutos**, informe quantas tentativas malsucedidas enviam um alerta, de 3 a 100000. 0 desativa.
4. Clique em **Salvar**.

Um alerta de SSH cita a conta, o endereço, como a conta fez login e o horário, por exemplo:

```
[server1] 🔑 SSH sign-in: admin from 203.0.113.10 (new address) with a key, 2026-11-27 10:31:05 +07
```

Vários logins no mesmo minuto vêm em uma única mensagem. Uma rajada de tentativas malsucedidas cita os endereços que mais tentaram:

```
[server1] ⚠️ 57 failed SSH sign-in attempts in the last 10 minutes, from 198.51.100.7 (40), 203.0.113.5 (17).
```

Como funciona:

- Nada fica vigiando o log do SSH o tempo todo. Uma vez por minuto, o painel lê o que o serviço SSH (`ssh.service` ou `sshd.service`) gravou no journal do sistema desde a última leitura, e lembra onde parou. Os alertas de SSH não custam nada enquanto estão desativados.
- Quando você ativa os alertas de SSH, eles começam daquele momento: logins anteriores nunca são avisados. Os endereços dos logins SSH dos últimos 30 dias contam como conhecidos.
- Para o painel, os endereços dos logins do log de atividades contam como conhecidos.
- No IPv6, todos os endereços do mesmo /64 contam como um único endereço, já que a maioria dos provedores dá um /64 por cliente. Até 500 endereços são lembrados para o SSH e 500 para o painel.
- Se o painel ficou parado por mais de uma hora, ele só lê a última hora do log do SSH quando volta.
- As tentativas malsucedidas são senhas erradas e nomes de conta desconhecidos. Com o login por senha desativado, as chaves recusadas não contam. No máximo um alerta de rajada é enviado por hora.
- Para bloquear os endereços que continuam tentando, instale o fail2ban na página **Firewall e SSH**. Veja [Proteção contra força bruta](./security#brute-force-protection-fail2ban).

### Alertas de vencimento de domínios {#domain-expiry}

Receba um aviso antes que o domínio de um site vença no registro (registry), para que ele possa ser renovado a tempo.

1. Vá até **Configurações** → **Alertas** e configure pelo menos um canal.
2. Em **Vencimento de domínios**, marque **Avisar 30, 14, 7 e 1 dia antes de o domínio de um site vencer**.
3. Clique em **Salvar**.

```
[server1] 📅 The domain example.com expires in 14 days, on 2027-01-13. Websites: shop.example.com. Renew it at your registrar.
```

Como funciona:

- O painel verifica o domínio registrado de cada site e dos aliases dele: `shop.example.com` e `www.example.com` contam como `example.com`, e `example.co.uk` conta como ele mesmo. Domínios de teste (`.test`, `.local`, `.internal` e afins) e endereços IP nunca são verificados.
- Ele consulta o registro por RDAP, o sucessor do WHOIS, uma vez por dia por domínio, com as consultas espalhadas ao longo do dia e no máximo uma requisição por minuto. A lista de registros vem da IANA e é baixada uma vez por mês. O WHOIS nunca é usado.
- **Privacidade:** cada registro vê o endereço deste servidor e quais domínios ele consulta; a IANA, para a lista, vê só o endereço. É por isso que a verificação vem desativada por padrão.
- Alguns domínios de país não têm servidor RDAP, como `.io`, `.de`, `.vn`, `.co`, `.me`, `.jp`, `.ru` e `.eu`. O vencimento deles aparece como desconhecido, e nenhum alerta é enviado para eles.
- Cada aviso é enviado uma vez: a 30, 14, 7 e 1 dia da data, e mais uma vez quando o domínio venceu. Um domínio que já está vencido quando é encontrado recebe só esse último alerta. Se o domínio for renovado, os avisos recomeçam a partir da nova data.
- Na aba **Visão geral** de um site, **Registro do domínio** mostra a data e os dias que faltam. **Não verificar** deixa aquele site de fora. Veja [Sites](./websites#open-a-website-s-settings).
- Quando o painel não consegue alcançar um registro, ele tenta de novo 6 horas depois e mantém a última data conhecida.

### Relatório diário {#daily-report}

Uma vez por dia, o painel pode enviar um breve resumo das últimas 24 horas pelos canais de alerta.

1. Vá até **Configurações** → **Alertas** e configure pelo menos um canal.
2. Em **Relatório diário**, marque **Enviar um relatório diário**.
3. Escolha a hora em **Às**, no fuso horário do servidor (definido na página [Sistema](./os)). O padrão é 08:00.
4. Se quiser, marque os canais em **Por**. Sem nenhum marcado, o relatório vai para todos os canais configurados.
5. Clique em **Salvar**. **Enviar um relatório de teste** envia agora mesmo um relatório das últimas 24 horas, com as configurações salvas.

O relatório é um texto simples que cabe em uma única mensagem do Telegram, do Discord ou do Slack, ou em um e-mail curto, com o assunto "Daily report:" (relatório diário) seguido do nome do servidor. Por exemplo:

```
[server1] 📊 Daily report, Dec 5 08:00 to Dec 6 08:00
Server: CPU 12% on average, 85% at most; memory 41%, 63% at most; disk 47% full, 20.8 GB free; swap 120 MB of 2.0 GB used.
Websites with failed checks: shop.example.com 98.6% up, down now.
Certificates ending soon: blog.example.com (5 days).
Domains ending soon: example.com (12 days).
Backups: 4 made, 1 failed: shop_db.
Panel sign-ins: 2 (admin from 203.0.113.10 ×2); 5 failed attempts.
SSH sign-ins: 1 (root from 198.51.100.7); 57 failed attempts.
Security check: 1 critical, 2 warnings; new: Root can sign in over SSH with a password.
Updates: 3 security updates waiting (12 in all). A restart is needed to finish installing updates.
Malware scan: findings in shop.example.com (3).
— Nefo
```

| Linha | O que diz |
|---|---|
| **Server** | as médias e os picos de CPU e memória, o uso do disco e o espaço livre, o swap |
| **Websites** | os [sites monitorados](./websites#monitoring) que falharam em uma verificação, com o uptime deles, e se estão fora do ar agora |
| **Certificates ending soon** | os certificados HTTPS que terminam em até 14 dias |
| **Domains ending soon** | os domínios que vencem em até 30 dias, quando os alertas de vencimento de domínios estão ativados |
| **Backups** | os backups feitos e os que falharam |
| **Panel sign-ins**, **SSH sign-ins** | quem fez login e de onde, e as tentativas malsucedidas |
| **Security check** | os problemas abertos depois da última [verificação de segurança](./security-check), e os que são novos desde o último relatório |
| **Updates** | as atualizações do sistema pendentes, as de segurança primeiro, e se é preciso reiniciar |
| **Malware scan** | os sites em que uma verificação nas últimas 24 horas encontrou algo |

- Uma linha fica de fora quando o painel não tem nada a dizer sobre ela, por exemplo a linha dos sites quando nenhum site é monitorado, ou a linha da verificação de segurança antes da primeira verificação.
- As listas longas são cortadas em alguns nomes seguidos de "and … more" (e mais …), para que o relatório fique abaixo de 2000 caracteres, o limite do Discord.
- O relatório é enviado uma vez por dia, nos primeiros minutos da hora escolhida. Se o painel ficar parado durante essa hora inteira, o relatório daquele dia é pulado. Um fuso horário alterado na página [Sistema](./os) vale na hora para o próximo relatório. Uma mudança feita fora do painel também vale se substituir `/etc/localtime`, como faz o `timedatectl`; se não, só depois que o painel reinicia.
- O relatório não roda nenhuma verificação por conta própria: ele lê o que o painel já sabe.

### Receber alertas pelo Telegram {#get-alerts-by-telegram}

1. No Telegram, abra o BotFather, envie `/newbot` e responda às perguntas dele. Ele responde com o token do bot: dígitos, dois-pontos e depois uma longa sequência de letras e dígitos.
2. Abra o seu novo bot e envie qualquer mensagem para ele. Um bot não consegue escrever para você antes que você escreva para ele.
3. Descubra o seu ID do chat, por exemplo com o userinfobot. É um número.
4. Em **Configurações** → **Alertas**, informe o **Token do bot** e o **ID do chat**.
5. Selecione **Salvar** e depois **Enviar um teste**.

Para enviar alertas a um grupo ou canal, acrescente o bot a ele antes. O ID do chat de um grupo começa com um sinal de menos. Para um canal público, você também pode informar o `@name` dele.

Depois de salvar, o token aparece como pontos. Deixe os pontos como estão para manter o token salvo. Se você apagar o **ID do chat** e salvar, o token também é removido.

### Receber alertas por e-mail {#get-alerts-by-e-mail}

Os e-mails de alerta são enviados direto pelo painel por um servidor SMTP, com configurações próprias, separadas do relay dos sites. Você pode usar a mesma conta do provedor.

1. Em **E-mail**, informe o **Servidor SMTP** e a **Porta** (587 por padrão).
2. Informe o **Nome de usuário** e a **Senha** da conta, se o servidor pedir login.
3. Informe os endereços **De** e **Para**.
4. Selecione **Salvar** e depois **Enviar um teste**.

Na porta 465, a conexão é criptografada desde o início. Nas outras portas, o painel usa STARTTLS quando o servidor o oferece. Se o servidor não o oferecer e houver um nome de usuário definido, o painel se recusa a enviar, para que a senha nunca viaje em texto claro. A senha salva aparece como pontos, como o token do Telegram.

### Receber alertas no Discord {#get-alerts-in-discord}

1. No Discord, abra as configurações do canal que deve receber os alertas e depois **Integrações** → **Webhooks** → **Novo webhook**.
2. Dê um nome ao webhook, se quiser, e depois selecione **Copiar URL do webhook**.
3. Em **Configurações** → **Alertas**, cole-a em **URL do webhook**, embaixo de **Discord**.
4. Selecione **Salvar** e depois **Enviar um teste**.

A URL tem a forma `https://discord.com/api/webhooks/<id>/<token>`. Os endereços em `discordapp.com` e as versões `ptb.` e `canary.` também funcionam, assim como `?thread_id=` para postar em uma thread. Os alertas com mais de 2000 caracteres, o limite do Discord, são cortados. As menções em um alerta, como `@everyone`, não notificam ninguém.

### Receber alertas no Slack {#get-alerts-in-slack}

1. Vá até [api.slack.com/apps](https://api.slack.com/apps), selecione **Create New App** → **From scratch** (criar um novo app do zero) e escolha o seu workspace.
2. Abra **Incoming Webhooks**, ative-o, depois selecione **Add New Webhook to Workspace** (adicionar um novo webhook ao workspace) e escolha o canal.
3. Copie a **Webhook URL**. Ela começa com `https://hooks.slack.com/services/`.
4. Em **Configurações** → **Alertas**, cole-a em **URL do webhook**, embaixo de **Slack**, selecione **Salvar** e depois **Enviar um teste**.

Só os incoming webhooks são aceitos: os webhooks de workflow do Slack esperam outros campos.

### Enviar alertas para um webhook {#send-alerts-to-a-webhook}

O webhook envia cada alerta como JSON para um endereço da sua escolha: o seu próprio script, o n8n, o Home Assistant, um chat que não está listado aqui. Em **Webhook**, informe a **URL do webhook** dele e, se o receptor confere assinaturas, um **Segredo para assinatura (opcional)** de 16 a 200 caracteres, sem espaços. Depois selecione **Salvar** e **Enviar um teste**.

Cada alerta é um `POST` com `Content-Type: application/json` e este corpo:

```json
{"server":"vps-1","text":"⚠️ The disk is 93% full.","time":"2026-11-26T08:15:00Z","kind":"alert"}
```

| Campo | Valor |
|---|---|
| `server` | O nome do host do servidor |
| `text` | O alerta, sem o nome do servidor. Os problemas resolvidos começam com "✅ Resolved:" (resolvido) |
| `time` | Quando ele foi enviado, em UTC, no formato RFC 3339 |
| `kind` | `alert`, `test` para **Enviar um teste**, ou `report` para o [relatório diário](#daily-report) e **Enviar um relatório de teste** |

Qualquer resposta 2xx conta como entregue. O painel espera no máximo 10 segundos, não segue redirecionamentos e não mostra a resposta do receptor, só o código de status dela.

#### Verificar a assinatura {#verify-the-signature}

Com um segredo, cada requisição tem o cabeçalho `X-Nefo-Signature: sha256=` seguido do HMAC-SHA256 do corpo, em hexadecimal, com o segredo como chave. Calcule-o sobre o corpo exatamente como foi recebido, antes de interpretar o JSON, e compare em tempo constante. Em Python:

```python
import hashlib, hmac

def verify(secret: bytes, body: bytes, signature: str) -> bool:
    expected = "sha256=" + hmac.new(secret, body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(expected, signature)
```

Em Node.js, compare `'sha256=' + crypto.createHmac('sha256', secret).update(rawBody).digest('hex')` com o cabeçalho usando `crypto.timingSafeEqual`, depois de conferir que os dois têm o mesmo tamanho. O corpo assinado inclui o `time`: recuse requisições com mais de alguns minutos para impedir repetições (replays).

#### Endereços que um webhook não pode usar {#webhook-addresses}

- A URL começa com `https://`. Um endereço `http://` simples só funciona depois que você marca **Permitir um endereço http:// (sem criptografia, para um receptor na sua própria rede)**: sem criptografia, o alerta e a assinatura dele podem ser lidos no caminho.
- Nenhum nome de usuário nem senha na URL, nenhum `#`, e no máximo 2048 caracteres.
- Para que o webhook não consiga chegar aos serviços do próprio servidor, o painel nunca se conecta a endereços de loopback (`127.0.0.0/8`, `::1`, `localhost`), endereços link-local (`169.254.0.0/16`, `fe80::/10`), serviços de metadados de nuvem (`169.254.169.254`, `100.100.100.200`, `168.63.129.16`, `fd00:ec2::254`), `0.0.0.0/8` nem endereços multicast. Um nome de host é conferido de novo a cada envio de alerta, nos endereços para os quais ele resolve, por isso um nome que aponta para `127.0.0.1` também é recusado.
- As redes privadas (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fd00::/8`) são permitidas, para um receptor em casa ou em um contêiner.

### URLs de webhook salvas {#saved-webhook-urls}

As URLs do Discord, do Slack e do webhook contêm o token delas, por isso depois de salvar elas aparecem como pontos, como o token do Telegram, e o segredo também. Deixe os pontos como estão para manter o valor salvo. Apague uma URL e salve para parar de usar aquele canal. Apagar a URL do webhook também remove o segredo dele e a permissão de http://.

### Enviar um alerta de teste {#send-a-test-alert}

**Enviar um teste** envia uma mensagem de teste por todos os canais salvos. **Enviar um relatório de teste** envia um [relatório diário](#daily-report) do mesmo jeito, pelos canais do relatório. Ele usa as configurações salvas, por isso selecione **Salvar** antes. O resultado mostra uma linha por canal, **Telegram**, **E-mail**, **Discord**, **Slack** ou **Webhook**, com **enviado** ou o erro. Se nenhum canal estiver configurado, o painel diz "Configure um canal primeiro e salve."

Para o Discord, o Slack e o webhook, o erro é um destes:

- **Não foi possível alcançar o webhook**, seguido do motivo, por exemplo `no such host` ou `connection refused`.
- **O webhook recusou a mensagem (HTTP 404…). Confira a URL dele.**: o receptor respondeu com algo diferente de um status 2xx. O Discord e o Slack acrescentam o motivo deles, como `Unknown Webhook` ou `invalid_token`. Um redirecionamento (3xx) também conta como recusa.
- **O webhook não respondeu em 10 segundos.**
- **… é um endereço de loopback, link-local ou de metadados de nuvem**: veja [Endereços que um webhook não pode usar](#webhook-addresses).

Quando um alerta real não pode ser enviado, o log do painel avisa, com o nome do canal, nunca com a URL dele.

### Os alertas e o dashboard {#alerts-and-the-dashboard}

A lista **Precisa de atenção** no **Dashboard** e o sino no canto superior direito só mostram os problemas enquanto você está com a sessão aberta, e eles verificam outras coisas, como o login com dois fatores e o firewall. Os alertas chegam até você quando você está longe. Veja [Ferramentas do sistema](./system#dashboard).
