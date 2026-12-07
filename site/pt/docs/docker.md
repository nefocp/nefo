---
title: Docker
description: Rode contêineres e projetos Compose, abra um terminal em um contêiner, gerencie imagens, redes e volumes, baixe imagens privadas e coloque um contêiner em um site atrás de um proxy reverso.
---

# Docker

O Nefo instala o Docker da sua distribuição e gerencia contêineres, projetos Compose, imagens, redes e volumes na página **Docker**, com um terminal em cada contêiner, e baixa imagens privadas com as credenciais que você salvar. Ele publica as portas dos contêineres só em 127.0.0.1, para que você as acesse por um site, e recusa projetos Compose que enfraqueceriam o servidor, como contêineres privilegiados ou portas abertas para a internet.

Esta página trata de cada aba, das verificações de segurança que o painel faz nos projetos Compose, de como os apps Docker da loja de aplicativos se encaixam e de como tornar um contêiner público por um site.

## Instalar o Docker {#install-docker}

Vá até **Software** → **Docker** e selecione **Instalar**. O painel instala o `docker.io` da sua distribuição, com o plugin Compose quando houver um. O item **Docker** do menu aparece assim que o Docker é instalado.

Se o plugin Compose faltar depois, o painel o instala na primeira vez que você iniciar um projeto Compose.

O Debian 12 não traz o Compose v2. Nele, o painel pega o plugin Compose, e só esse pacote, do repositório do Docker (`download.docker.com`). Ele confere a chave de assinatura do repositório com a que vem no Nefo e fixa o apt para que o próprio Docker (`docker.io`) continue vindo do Debian, com as atualizações de segurança do Debian. O plugin é atualizado junto com seus outros pacotes. Desinstalar o Docker também remove o repositório. A aba **Compose** mostra a versão do plugin e de onde ele vem.

No Debian 13, o comando `docker` vem em um pacote próprio, `docker-cli`, e o Compose v2 é o pacote `docker-compose` do Debian. O painel instala os dois junto com o Docker, a partir do Debian.

Para desinstalar o Docker, veja [Software](./software#when-an-uninstall-is-refused). A desinstalação é recusada enquanto existirem contêineres, projetos Compose ou apps Docker.

## Por que as portas ficam em 127.0.0.1 {#why-ports-stay-on-127-0-0-1}

As portas que o Docker publica escapam do firewall ufw: um contêiner publicado em todos os endereços fica aberto para a internet, diga o ufw o que disser. Por isso o painel:

- publica os contêineres que inicia só em `127.0.0.1`;
- recusa projetos Compose que publiquem uma porta em qualquer outro endereço.

Para tornar um contêiner público, coloque um site na frente dele. Veja [Colocar um contêiner em um site](#put-a-container-on-a-website).

## Contêineres {#containers}

A aba **Contêineres** lista todos os contêineres do servidor, rodando ou não, com a imagem, o estado, as portas e as redes. Os contêineres dos projetos Compose e dos apps da loja de aplicativos também aparecem aqui.

A linha de cada contêiner tem um botão **Iniciar** ou **Parar**, e as outras ações ficam no menu dela:

| Ação | O que faz |
|---|---|
| **Iniciar** / **Parar** | Inicia ou para o contêiner |
| **Terminal** | Abre um shell dentro do contêiner. Só para contêineres rodando |
| **Reiniciar** | Reinicia o contêiner |
| **Logs** | Mostra as últimas 200 linhas da saída dele, com data e hora |
| **Excluir** | Remove o contêiner, mesmo enquanto ele roda |

::: warning
**Excluir** perde os dados do contêiner, a menos que eles estejam guardados em um volume.
:::

### Rodar um contêiner {#run-a-container}

1. Na aba **Contêineres**, selecione **Rodar um contêiner**.
2. Preencha:
   - **Imagem**, como `nginx:alpine`;
   - **Nome do contêiner**, como `my-app`;
   - **Porta neste servidor** (1024 a 65535) e **Porta no contêiner**, se o contêiner servir algo;
   - **Variáveis de ambiente (uma NAME=value por linha)**, como `TZ=UTC`.
3. Selecione **Iniciar**.

O painel baixa a imagem, se for preciso, e inicia o contêiner com a política de reinício `unless-stopped`, para que ele volte depois de uma reinicialização. A porta é publicada só em `127.0.0.1`.

### Terminal em um contêiner {#terminal-in-a-container}

Selecione **Terminal** para abrir um shell dentro de um contêiner que está rodando. O painel usa o `bash` quando a imagem o tem, e o `sh` caso contrário. A sessão termina quando você fecha a janela ou depois de 30 minutos sem digitação.

## Projetos Compose {#compose-projects}

Um projeto Compose é um `compose.yaml` que roda vários contêineres juntos. O painel guarda cada projeto em `/var/lib/panel-compose/<name>/compose.yaml`, que só o root pode ler, e o roda como o projeto Compose `panel-<name>`.

### Criar um projeto {#create-a-project}

1. Vá até **Docker** → **Compose** e selecione **Novo projeto**.
2. Informe um **Nome do projeto**: letras minúsculas, dígitos e hifens, com até 40 caracteres. Os contêineres recebem o nome `panel-<name>-<service>-1`.
3. Escreva o arquivo no campo `compose.yaml`. **Inserir exemplo** preenche um pequeno exemplo que funciona.
4. Selecione **Criar e iniciar**.

O painel confere o arquivo, salva-o e inicia os contêineres, baixando as imagens de que precisa. Os caminhos relativos no arquivo, como `./data:/data`, se referem à pasta do projeto.

Um projeto mínimo:

```yaml
services:
  web:
    image: traefik/whoami
    restart: unless-stopped
    ports:
      - "127.0.0.1:8081:80"
```

O `compose.yaml` pode ter até 64 KB.

### Editar um projeto {#edit-a-project}

Abra o menu de um projeto e selecione **Editar**. Altere o arquivo e selecione **Salvar e aplicar**. O painel confere o novo arquivo, salva-o e recria os contêineres cuja configuração mudou. Os contêineres dos serviços que você tirou do arquivo também são removidos.

### Ações do projeto {#project-actions}

| Ação | O que faz |
|---|---|
| **Iniciar** | Confere o arquivo e inicia os contêineres |
| **Parar** | Para os contêineres |
| **Reiniciar** | Reinicia os contêineres |
| **Atualizar imagens** | Confere o arquivo, baixa imagens mais novas e recria os contêineres |
| **Remover contêineres** | Para e remove os contêineres. Os volumes e o `compose.yaml` são mantidos |
| **Logs** | As últimas 200 linhas de cada contêiner |
| **Excluir** | Remove os contêineres, as redes e a pasta do projeto com o `compose.yaml`. Marque **Excluir também os volumes (os dados neles se perdem)** para excluir os volumes também. As imagens são mantidas |

### Verificações de segurança {#safety-checks}

Antes de salvar um projeto, e antes de cada início e atualização, o painel pede ao Compose a configuração final, com includes, extends e variáveis resolvidos. Ele recusa um projeto que enfraqueceria o servidor:

| Recusado | Por quê |
|---|---|
| `privileged: true` | Um contêiner privilegiado tem controle total do servidor |
| `network_mode`, `pid`, `ipc`, `userns_mode` ou `cgroup` definidos como `host`, ou uma rede chamada `host` ou com o driver `host` | O contêiner compartilharia o próprio namespace do servidor |
| `network_mode`, `pid` ou `ipc` definidos como `container:<name>` para um contêiner fora do projeto | O contêiner compartilharia a rede ou os processos de outro contêiner. Para um serviço do mesmo projeto, use `service:<name>` |
| Qualquer `cap_add` | Privilégios extras para o contêiner |
| Qualquer `devices` ou `device_cgroup_rules` | Dispositivos do host entregues a um contêiner |
| `security_opt` que não seja `no-new-privileges` | Opções como `seccomp=unconfined` ou `apparmor=unconfined` enfraquecem o isolamento do contêiner |
| Qualquer `sysctls` | Configurações do kernel |
| Uma porta sem `127.0.0.1` ou `::1` como endereço do host, como `"8080:80"`, ou uma porta sem número publicado | O Docker escutaria em todos os endereços, passando por cima do firewall |
| Um bind mount de `/etc`, `/root`, `/boot`, `/proc`, `/sys`, `/dev` ou de qualquer coisa dentro deles | As pastas do sistema dão a um contêiner o controle do servidor |
| Um bind mount do socket do Docker, `/var/run/docker.sock` ou `/run/docker.sock`, ou de uma pasta que o contenha, como `/`, `/var`, `/var/run` ou `/run` | O socket dá a um contêiner o controle do Docker e, portanto, do servidor |
| Um volume nomeado cuja opção `device` seja um desses caminhos, e secrets ou configs lidos de um desses caminhos | As mesmas pastas, montadas de outro jeito |

Os caminhos são conferidos como estão escritos e depois de seguir os links simbólicos. `/etc/localtime` e `/etc/timezone` podem ser montados somente leitura (`:ro`), para que um contêiner use o fuso horário do servidor.

Quando uma verificação falha, o editor mostra qual serviço e qual configuração foram recusados. Nada é salvo nem iniciado.

## Imagens {#images}

A aba **Imagens** lista as imagens locais com o tamanho, a data de criação e os contêineres que as usam (**Usada por**).

- **Baixar imagem** baixa uma imagem, como `nginx:alpine` ou `ghcr.io/acme/api:1.4`, ou a versão mais nova dela se a tag tiver mudado, em uma tarefa com log. Em um registro salvo na aba **Registros**, o painel entra com as credenciais dele (veja [Registros privados](#private-registries)).
- **Remover** exclui uma imagem. Se houver contêineres que a usam, o painel diz quais e pergunta de novo antes de remover a imagem mesmo assim.
- **Remover não usadas** exclui todas as imagens que nenhum contêiner usa. Elas são baixadas de novo quando forem necessárias.

As imagens também são baixadas quando você roda um contêiner, inicia um projeto Compose ou seleciona **Atualizar imagens**.

## Redes {#networks}

Contêineres na mesma rede se encontram pelo nome: em uma rede com dois contêineres chamados `api` e `db`, o `api` se conecta ao `db` no endereço `db`.

A aba **Redes** lista as redes do Docker: as do próprio Docker (`bridge`, `host` e `none`), as dos projetos Compose e dos apps da loja de aplicativos, e as suas. Cada uma mostra o driver, a sub-rede e o gateway, se é **Interna**, o projeto Compose ou app a que pertence, e os contêineres conectados, rodando ou parados, com o endereço e os aliases deles. A coluna **Redes** da aba **Contêineres** mostra as redes de cada contêiner.

### Criar uma rede {#create-a-network}

1. Vá em **Docker** → **Redes** e selecione **Nova rede**.
2. Informe um **Nome da rede**: de 2 a 64 letras, dígitos, pontos, hifens ou sublinhados. `bridge`, `host`, `none` e nomes que começam com `panel-` ou `panelapp-` ficam reservados para o Docker e para os projetos e apps do painel.
3. Opcional: informe uma **Sub-rede (opcional)** de `/8` a `/29`, como `172.30.0.0/24`, e um **Gateway (opcional)** dentro dela. Deixe a sub-rede vazia e o Docker escolhe uma livre; deixe o gateway vazio e ele é o primeiro endereço da sub-rede.
4. Opcional: marque **Interna: os contêineres dela se encontram, mas não acessam a internet**.
5. Selecione **Criar**.

O painel recusa uma sub-rede que se sobreponha a outra rede do Docker ou a um dos endereços do próprio servidor, e as faixas `0.0.0.0/8`, `127.0.0.0/8`, `169.254.0.0/16` e de `224.0.0.0` para cima.

O painel cria só redes bridge, com endereços IPv4. Redes overlay, macvlan e ipvlan precisam de um swarm ou de módulos do kernel de que um único servidor não precisa.

### Conectar um contêiner {#connect-a-container}

Na linha de uma rede, selecione **Conectar um contêiner**, escolha o **Contêiner** e, se quiser, um **Alias (opcional)**: outro nome pelo qual os demais contêineres da rede o encontram. O contêiner entra na rede na hora, mesmo rodando, e mantém as outras redes dele. O **×** ao lado de um contêiner da rede o desconecta.

Os contêineres de um projeto Compose voltam às redes do `compose.yaml` sempre que o Compose os recria (**Salvar e aplicar**, **Atualizar imagens**): para manter o contêiner de um projeto em uma rede, declare essa rede no `compose.yaml` dele como rede externa.

### Excluir uma rede {#delete-a-network}

**Excluir** remove uma rede que nenhum contêiner usa, rodando ou parado: desconecte-os antes. As redes do próprio Docker não podem ser excluídas, e as dos projetos Compose e apps são removidas junto com o projeto ou app.

## Volumes {#volumes}

Um volume guarda os dados de um contêiner fora dele, então os dados continuam lá quando o contêiner é removido ou recriado.

A aba **Volumes** lista os volumes do Docker com os contêineres que os usam, rodando ou parados, e o projeto Compose ou app a que pertencem. Um volume que o Docker criou para um contêiner sem dar nome aparece como **Anônimo**.

### Criar um volume {#create-a-volume}

Selecione **Novo volume**, informe um **Nome do volume** (de 2 a 64 letras, dígitos, pontos, hifens ou sublinhados) e selecione **Criar**. O volume usa o driver `local` do Docker: os dados ficam em `/var/lib/docker/volumes/<name>/_data` neste servidor.

Um projeto Compose o usa como volume externo:

```yaml
services:
  cache:
    image: redis:7-alpine
    volumes:
      - cache-data:/data
volumes:
  cache-data:
    external: true
```

### Tamanhos {#sizes}

A lista não mostra os tamanhos sozinha, porque medi-los exige ler todos os arquivos de todos os volumes. Selecione **Medir tamanhos** para medi-los uma vez: o painel percorre a pasta de cada volume com a prioridade de CPU e de disco mais baixa, sem seguir links simbólicos, e para depois de um minuto ou de dois milhões de arquivos no total (o tamanho então diz "mais de …"). Só uma medição roda por vez. Volumes de outros drivers não mostram tamanho.

### Excluir um volume {#delete-a-volume}

**Excluir** pede que você digite o nome do volume. O painel recusa enquanto um contêiner usa o volume, mesmo parado: remova o contêiner antes. Os dados de um volume excluído não podem ser recuperados.

### Remover volumes não usados {#remove-unused-volumes}

**Remover não usados** primeiro lista os volumes que nenhum contêiner usa, rodando ou parado, nenhum marcado. Marque os que quiser remover, ou selecione **Selecionar tudo**, e confirme: o painel os remove um a um em uma tarefa com log, e mantém um volume que algum contêiner tenha começado a usar nesse meio-tempo.

Os volumes não usados dos projetos Compose e apps do painel nunca entram nessa lista, só são citados abaixo dela: um projeto parado, ou cujos contêineres foram removidos com **Remover contêineres**, ainda precisa dos dados. Se não precisar mais, exclua esse volume com **Excluir**, ou exclua o projeto com **Excluir também os volumes (os dados neles se perdem)**.

## Registros privados {#private-registries}

Para baixar imagens privadas, por exemplo do `ghcr.io` do GitHub, do registro do GitLab ou do seu próprio registro, salve as credenciais do registro na aba **Registros**:

1. Selecione **Adicionar registro**.
2. Informe o **Endereço do registro**: o nome do host e, se precisar, a porta, como `ghcr.io`, `registry.gitlab.com` ou `registry.example.com:5000`. Para o Docker Hub, informe `docker.io`.
3. Informe o **Usuário** e a **Senha ou token**. Se o registro oferecer tokens que só leem imagens, como um token do GitHub com `read:packages`, use um deles.
4. Selecione **Testar**: o painel entra com eles e diz se o registro recusou a senha, se não foi possível alcançá-lo ou se o certificado dele não é confiável.
5. Selecione **Salvar**.

O painel guarda até 20 registros, um login por endereço. Ele só entra por HTTPS; HTTP simples só é aceito para `localhost` e `127.0.0.1`. O painel nunca muda as configurações do Docker, como os `insecure-registries` dele.

**Editar** muda o usuário ou a senha; deixe **Senha ou token** vazio para manter a salva. Um endereço novo precisa da senha de novo: uma senha salva só é enviada ao endereço com que foi salva.

### Quando o painel as usa {#when-the-panel-uses-them}

O painel usa as credenciais de um registro quando baixa uma imagem desse registro: **Baixar imagem**, **Rodar um contêiner**, quando um projeto Compose é iniciado, salvo ou atualiza as imagens (**Atualizar imagens**), e quando a [loja de aplicativos](./apps) instala, inicia ou atualiza um app. Uma imagem pertence ao registro do começo do nome dela: `ghcr.io/acme/api:1.4` ao `ghcr.io`, e um nome sem host, como `nginx:alpine`, ao Docker Hub (`docker.io`). O log da tarefa cita os registros cujas credenciais ela usou.

Imagens de outros registros são baixadas como antes, sem credenciais. Se você salvar sua conta do Docker Hub (`docker.io`), o painel baixa as imagens do Docker Hub, inclusive as da loja de aplicativos, com essa conta, dentro do limite de downloads dela em vez do limite anônimo.

### Como são guardadas {#how-they-are-kept}

- No banco de dados do painel, que só o root lê. A lista mostra só os últimos caracteres da senha, e uma chave de API somente leitura vê só os endereços dos registros.
- Para cada comando que precisa delas, o painel as grava em uma pasta temporária de configuração do Docker em `/run/nefo-docker`, que só o root lê, passa essa pasta ao Docker com `docker --config` e a apaga quando o comando termina. A senha nunca aparece em uma linha de comando nem em um log, e o `/root/.docker/config.json` nunca é gravado. **Testar** funciona do mesmo jeito, com o `docker login` lendo a senha da entrada padrão.
- Esses comandos não usam nenhum auxiliar de credenciais do Docker (como `docker-credential-pass` ou `docker-credential-secretservice`).

As credenciais que você mesmo salvou com `docker login` em `/root/.docker/config.json` continuam valendo para os registros de que o painel não tem credenciais. Mas um comando que usa as credenciais do painel não lê esse arquivo: salve na aba **Registros** cada registro privado de que um projeto Compose baixa imagens.

## Mudar para um servidor novo {#moving-to-a-new-server}

O backup das [configurações do painel](./backups#panel-settings) traz, no grupo **Docker** de [Mover um servidor inteiro](./restore-new-server#move-a-whole-server):

- as redes que você criou, com a sub-rede, o gateway e a configuração **Interna**. Uma rede criada fora do painel com configurações que o painel não define (outro driver, IPv6, opções do driver) fica como **Manual**, uma cuja sub-rede se sobrepõe a uma rede do servidor novo fica como **Recusado**, e uma com o mesmo nome lá fica como **Já existe aqui**;
- os registros privados com as credenciais. Um com o mesmo endereço lá fica como **Já existe aqui**.

O Docker precisa estar instalado no servidor novo, ou estar no software do backup, que a mudança instala primeiro.

Contêineres que você rodou, projetos Compose, imagens e volumes não são levados. Os apps da loja de aplicativos voltam com os backups de app deles (veja [Backups de apps](./backups#app-backups)). Para levar um projeto Compose, copie o `compose.yaml` dele de `/var/lib/panel-compose/<name>/` e crie o projeto de novo. Para levar os dados de um volume, pare os contêineres que gravam nele, faça um backup **Pasta** da pasta dele `/var/lib/docker/volumes/<name>/_data`, crie um volume com o mesmo nome no servidor novo e restaure o backup lá.

## Apps Docker da loja de aplicativos {#docker-apps-from-the-app-store}

A [loja de aplicativos](./apps) instala apps Docker como Ghost, Uptime Kuma, n8n e Gitea. Eles rodam como projetos Compose que o painel escreve a partir da receita de cada app:

- Os arquivos e os dados deles ficam em `/var/lib/panel-apps/<name>`, e o projeto Compose se chama `panelapp-<name>`. Eles não aparecem na aba **Compose**, mas os contêineres deles aparecem na aba **Contêineres**.
- Eles passam pelas mesmas verificações de segurança que os seus próprios projetos.
- Cada app Docker recebe o seu próprio site. Os apps de serviço, como PostgreSQL, MongoDB e Ollama, não têm site e escutam só em `127.0.0.1`.

Gerencie esses apps em **Loja de aplicativos** → **Instalados**, onde você os inicia, para, atualiza e faz backup deles. Veja [Loja de aplicativos](./apps) para removê-los, e [Backups](./backups#app-backups) para os backups deles.

## Colocar um contêiner em um site {#put-a-container-on-a-website}

Um site pode encaminhar os visitantes para a porta de um contêiner em `127.0.0.1`. O servidor web então funciona como um proxy reverso, e você pode dar ao site um certificado SSL.

1. Publique a porta do contêiner em `127.0.0.1`, por exemplo `127.0.0.1:8081:80` no `compose.yaml`, ou `8081` em **Porta neste servidor** em **Rodar um contêiner**.
2. Vá até **Sites** e selecione **Adicionar site**.
3. Informe o **Domínio**, como `app.example.com`.
4. Em **Tipo**, escolha **App (Node.js, Python, Java…) atrás de um proxy**.
5. Em **Porta em que o app escuta (127.0.0.1)**, informe a mesma porta, `8081`.
6. Deixe **Comando de início (opcional)** vazio: o Docker roda o app.
7. Selecione **Criar site**.

A porta precisa estar entre 1024 e 65535, e não pode ser a porta do painel, a 3306 (MariaDB), a 5432 (PostgreSQL), a 6379 (Redis), a 11211 (Memcached), a 33060 (o protocolo X do MySQL) nem a 7809 (onde o Nefo 0.25 e anteriores recebiam os webhooks do Git). Dois sites de app não podem usar a mesma porta, e um site de app não pode usar a porta de um [programa em segundo plano](./system#background-programs).

Depois obtenha um certificado para o site, veja [Certificados SSL](./ssl). Veja [Sites](./websites) para as outras configurações do site.

O tipo **Proxy reverso para outro endereço** também funciona para um contêiner: ele encaminha para qualquer endereço, como `http://127.0.0.1:8081`, com opções para o cabeçalho Host, WebSocket e um tempo limite. Veja [Sites de proxy reverso](./websites#reverse-proxy-websites).
