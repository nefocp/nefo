---
title: Restaurar em um novo servidor
description: Encontre os backups do seu armazenamento S3, SFTP ou Google Drive a partir de um novo servidor Nefo, restaure sites que ainda não existem nele com os seus bancos de dados, mova um servidor inteiro com as configurações do painel, e descriptografe uma cópia de backup manualmente.
---

# Restaurar em um novo servidor

Se um servidor for perdido, um novo servidor com o Nefo pode encontrar os backups no seu armazenamento remoto (compatível com S3, SFTP ou Google Drive) com **Encontrar backups**, e restaurá-los. Um site que não existe no novo servidor é criado de novo a partir do backup, com o domínio, os aliases, a versão do PHP, os arquivos e os bancos de dados. Isso funciona a partir da v0.24.0.

Com um backup das **Configurações do painel** ao lado dos backups dos sites, o novo servidor também assume as configurações e os certificados dos sites, as tarefas cron, os programas em segundo plano, as chaves SFTP, as regras do firewall e o resto, em uma única tarefa: veja [Mover um servidor inteiro](#move-a-whole-server).

Esta página trata de como encontrar os backups, de como mover um servidor inteiro, do que uma restauração cria e do que não cria, de outros tipos de backup e de como descriptografar uma cópia manualmente. Para os backups em geral, veja [Backups](./backups).

## Do que você precisa {#what-you-need}

- os dados de acesso do armazenamento: o bucket e as chaves dele, a conta SFTP ou um cliente OAuth do Google do mesmo projeto do Google Cloud;
- a frase secreta, se as cópias estiverem criptografadas;
- um servidor com o Nefo, um servidor web, as versões do PHP que os seus sites usam, e MariaDB ou MySQL (veja [Primeiros passos](./first-steps#set-up-the-server)).

## Como restauro um site em um novo servidor? {#restore-on-another-server}

1. Instale o Nefo no novo servidor e depois o servidor web, o PHP e o MariaDB (veja [Primeiros passos](./first-steps)).
2. Vá até **Backups** → **Armazenamento remoto** e configure o mesmo armazenamento: o mesmo bucket e a mesma pasta, o mesmo servidor e pasta SFTP, ou a mesma pasta do Google Drive. No Google Drive, use o mesmo projeto do Google Cloud (veja [Google Drive](./backups#google-drive)). Marcar **Criptografar os backups antes do envio** com a frase secreta antiga é opcional: você também pode informar a frase secreta no passo 4.
3. Selecione **Encontrar backups** na linha do armazenamento. O painel lista os arquivos de backup do armazenamento que não estão na sua lista de backups e lê o início de cada um (o `manifest.json` dele): do que ele faz backup, quando foi feito, o tamanho, a versão do PHP e os bancos de dados, e para um site o endereço do proxy reverso, o comando de início do app e as diretivas próprias do servidor web. Ele não baixa o resto.
4. Se alguns backups criptografados não abrirem com a frase secreta do armazenamento, informe a frase secreta com que eles foram enviados e selecione **Ler**.
5. Selecione **Adicionar à lista** em um backup, ou **Adicionar todos à lista (…)**, com o número de backups que o painel conseguiu ler. Nada muda no servidor: os backups agora estão na lista de **Backups**, guardados só no armazenamento. Em um armazenamento que criptografa, um backup sem criptografia é marcado como **Sem criptografia**, e adicioná-lo pede sua confirmação (veja [Backups encontrados em um armazenamento](#found-backups)).
6. Restaure cada um com **Restaurar**, como em [Restaurar um backup](./backups#restore-a-backup). **Restaurar** na lista de encontrados faz os passos 5 e 6 de uma vez.

Um backup que o painel não consegue ler fica na lista com o motivo, como uma frase secreta errada, um arquivo danificado ou um manifesto que cita outro site, diferente do da pasta em que ele está. **Procurar de novo** lê o armazenamento de novo.

Os backups encontrados em um armazenamento não têm checksum registrado na lista, e nunca terão: cada restauração lê o arquivo compactado inteiro uma vez antes de alterar qualquer coisa, de modo que um arquivo danificado é recusado. O painel não tem como saber quem os fez, então os restaura com menos permissões do que os próprios backups: veja [Backups encontrados em um armazenamento](#found-backups).

## Mover um servidor inteiro {#move-a-whole-server}

O backup de um site traz de volta o site, os arquivos e os bancos de dados dele. Um backup das **Configurações do painel** (veja [Configurações do painel](./backups#panel-settings)) traz de volta o que o painel configurou em volta deles: o software, as configurações e os certificados dos sites, as chaves SFTP, o deploy pelo Git, as tarefas cron, os programas em segundo plano, as regras do firewall, os alertas, os armazenamentos e os agendamentos de backup. Com os dois no mesmo armazenamento, um novo servidor assume o lugar do antigo em uma única tarefa, a partir da v0.27.0.

### No servidor antigo {#on-the-old-server}

1. Configure um armazenamento remoto, com **Criptografar os backups antes do envio** (veja [Armazenamento remoto](./backups#remote-storage)).
2. Adicione um agendamento de **Todos os sites** com **Enviar também para o armazenamento remoto**, e um de **Configurações do painel**, também enviado (veja [Backups automáticos](./backups#automatic-backups)). Os bancos de dados ligados a um site estão no backup dele; acrescente **Todos os bancos de dados** para os que não pertencem a nenhum site.
3. Logo antes de uma migração planejada, selecione **Fazer backup agora** para **Configurações do painel** e para os sites que mudaram desde o último backup, com **Enviar também para o armazenamento remoto**.

### No servidor novo {#on-the-new-server}

1. Instale o Nefo (veja [Instalação](./install)). O servidor web, o PHP e os outros softwares podem vir do backup.
2. Vá até **Backups** → **Armazenamento remoto** e configure o mesmo armazenamento, com a frase secreta antiga se as cópias estiverem criptografadas.
3. Selecione **Encontrar backups** na linha dele. O backup das configurações do painel aparece com o nome de host do servidor antigo e a frase **As configurações do painel desse servidor: restaure para trazer esse servidor para cá.** Os backups dos sites também aparecem; você não precisa adicioná-los à lista.
4. Selecione **Restaurar** no backup das configurações do painel. A janela **Mover (servidor antigo) para este servidor** o lê e lista o que ele configuraria aqui, grupo por grupo, na ordem em que a restauração os aplica.
5. Confira as marcações (veja [O que a janela lista](#what-the-dialog-lists)). Os itens com a etiqueta **Confira** rodam comandos, alteram o firewall ou decidem para onde vão os dados e os alertas: leia-os antes de marcá-los.
6. Digite o nome de host do servidor antigo e selecione **Mover para cá**.

A migração roda como uma única tarefa, com o progresso no log. Ela instala primeiro o software marcado, depois restaura cada site marcado a partir do backup mais recente dele no armazenamento, e então aplica as configurações dos sites, as tarefas cron, os programas em segundo plano, o firewall, os serviços do painel e os agendamentos. Um item que falha é registrado no log, e os outros seguem; a última linha diz quantos itens foram aplicados e quais falharam. Instalar o software e restaurar sites grandes leva o mesmo tempo que fazer isso manualmente.

Restaurar de novo o backup das configurações do painel mais tarde não tem risco: o que já foi aplicado aparece como **Já existe aqui**, e você pode marcar o que deixou de fora da primeira vez.

A conta de administrador não está no backup: o novo servidor mantém o próprio administrador, a senha, a chave de dois fatores, as chaves de API, a porta e o caminho de entrada.

### O que a janela lista {#what-the-dialog-lists}

Cada item tem um status. Só os itens com **Novo** podem ser marcados:

| Status | Significado |
|---|---|
| **Novo** | Ainda não existe neste servidor. Já vem marcado, exceto os itens com a etiqueta **Confira** em um backup encontrado em um armazenamento e as configurações de um site que existe aqui |
| **Já existe aqui** | Este servidor já o tem, por isso a migração o pula |
| **O site não está aqui** | Pertence a um site que não está neste servidor e que esta migração não restaura |
| **Nenhum backup encontrado** | Não há backup do site no armazenamento. Selecione **Encontrar backups** no armazenamento e depois abra a janela de novo |
| **Recusado** | A migração nunca o aplica; a linha de baixo diz por quê |
| **Manual** | O painel não consegue configurá-lo a partir do backup; a linha de baixo diz o que fazer |
| **Indisponível aqui** | Este servidor não pode tê-lo, como um software que o sistema dele não oferece |

O que cada grupo faz no novo servidor:

| Grupo | O que a migração faz |
|---|---|
| **Software** | Instala o servidor web, as versões do PHP, os bancos de dados, o Redis, as versões do Node.js e o Docker, como na página **Software**. Um servidor com outro servidor web fica com o dele, e os sites são configurados para esse servidor web |
| **Sites** | Restaura cada site a partir do backup mais recente dele no armazenamento que guarda o backup das configurações do painel, como descrito em [Restaurar um site que não existe aqui](#restoring-a-website-that-doesn-t-exist-here). Um site que existe aqui é pulado. O site de um app Docker fica como **Manual**: instale o app pela loja de aplicativos e depois restaure o backup do app |
| **Certificados** | Instala cada certificado com a chave privada dele, antes das configurações que precisam dele (o redirecionamento para HTTPS e o HSTS). Este servidor renova um certificado do Let's Encrypt a partir de 30 dias antes de ele expirar, assim que o DNS do site apontar para cá. Um certificado expirado fica como **Recusado** |
| **Configurações dos sites** | Limites do PHP, o log lento do PHP e o limite de tempo, proteção por senha, redirecionamentos, HTTPS, cache de página, proteção, endereços bloqueados e a verificação de expiração do domínio quando ela deixava o site de fora. Para um site que existe aqui, elas começam desmarcadas, por isso as configurações atuais dele ficam, a menos que você as marque |
| **Contas SFTP** | Ativa o SFTP com as mesmas chaves, para que as mesmas chaves privadas consigam entrar. As senhas não são levadas: uma conta que entrava só com senha fica como **Recusado**; defina uma nova senha na aba **SFTP** do site |
| **Deploy com Git** | O mesmo repositório, branch, pasta, script e segredo do webhook, para que o webhook do repositório continue funcionando. A chave de deploy é nova: o log a mostra; adicione-a ao repositório |
| **Monitoramento** | Como no servidor antigo |
| **Acessos ao Redis** | O mesmo nome de usuário, a mesma senha e o mesmo banco de dados, para que a configuração do site continue funcionando. Quando isso não é possível aqui, um novo acesso com uma nova senha, e um aviso no log. O Redis precisa estar instalado |
| **Tarefas cron** | Como o usuário do site, ou como root. As tarefas que já existem aqui com o mesmo horário e o mesmo comando são puladas |
| **Programas em segundo plano** | Iniciados como o usuário do site, com o mesmo comando, a mesma pasta e o mesmo ambiente |
| **Firewall** | Acrescenta ao ufw as regras que o painel sabe criar (permitir ou bloquear uma porta, de qualquer lugar ou de um endereço). **Ativar o firewall** mantém abertas as portas do SSH, do painel e dos sites. As regras da porta do painel antigo não estão no backup: este servidor abre a sua. Se este servidor não tem o ufw (o Debian não traz), **Instalar o ufw** vem primeiro: ele fica desligado até o firewall ser ativado. Os redirecionamentos de portas são verificados neste servidor como a página **Firewall e SSH** verifica, antes de serem acrescentados: o que ela recusa falha, com o motivo no log. |
| **Segurança** | Instala o fail2ban e depois as jails dos sites, com os endereços que elas nunca bloqueiam. O bloqueio por país é verificado antes pela proteção contra bloqueio deste servidor, com o seu endereço e as sessões abertas, e recusado se deixaria você de fora. O agendamento da verificação de todos os sites |
| **Alertas** | Os canais de alerta, com os endereços e os tokens deles, os alertas ativados e o relatório diário |
| **Armazenamento remoto** | Os armazenamentos, salvos só depois que o teste de conexão passa. Um servidor SFTP precisa apresentar a chave de host em que o servidor antigo confiava |
| **DNS** | As contas de provedores de DNS, com as credenciais. Cada uma é verificada com o provedor antes de ser salva, como quando você a adiciona em **Configurações** → **Provedores de DNS**. Uma conta com as mesmas credenciais aqui aparece como **Já existe aqui** |
| **E-mail** | O relay de e-mail |
| **Outras configurações** | Por quanto tempo o histórico de monitoramento e os bancos de dados excluídos são guardados, quando o servidor antigo não usava o padrão. Um servidor que fez a própria escolha a mantém, a menos que você marque o item |
| **Docker** | As redes do Docker criadas na aba **Redes**, com a sub-rede, o gateway e a configuração **Interna**, e os registros privados com as credenciais. O Docker precisa estar instalado, por esta mudança ou antes. Uma rede criada com configurações que o painel não define fica como **Manual**, e uma cuja sub-rede se sobrepõe a uma rede daqui fica como **Recusado**. Contêineres, projetos Compose, imagens e volumes não são levados: veja [Docker](./docker#moving-to-a-new-server) |
| **Backups automáticos** | Os agendamentos, com os horários, o número de backups a manter, os arquivos que ficam de fora e os alvos pulados |

### O que a migração nunca faz {#what-the-move-never-does}

- Uma regra de firewall que bloqueia o SSH, a porta do painel ou uma faixa de portas fica como **Recusado**: uma migração nunca deixa você trancado do lado de fora. As regras em uma forma que o painel não cria (perfis de aplicativo, limites, regras de saída) ficam como **Manual**.
- Uma tarefa cron de um usuário Linux que não é nem o root nem o usuário de um site fica como **Recusado**.
- Ela não sobrescreve o que este servidor tem: um site, uma tarefa cron, um programa, uma regra ou um agendamento que existe aqui é pulado, e as configurações de um site que existe aqui só são aplicadas se você marcá-las.
- Ela só aplica o que a janela mostrou. Cada item leva um checksum do que faz; a migração lê o backup de novo e pula um item cujo conteúdo mudou desde que a janela o mostrou, com "the backup says something else now" (o backup agora diz outra coisa) no log.

### Um backup das configurações do painel encontrado em um armazenamento {#found-panel-backup}

Qualquer pessoa que pode gravar no armazenamento pode colocar ali um backup das configurações do painel, ou alterar um. Um backup que **Encontrar backups** achou não tem checksum registrado, por isso o painel não tem como saber quem o fez (veja [Backups encontrados em um armazenamento](#found-backups)). A janela então avisa sobre isso, e todo item com a etiqueta **Confira** começa desmarcado e mostra exatamente o que configuraria:

- as tarefas cron do root, com o horário e o comando;
- as tarefas cron e os programas em segundo plano de um site que já existe aqui;
- os programas em segundo plano, com o comando, a pasta e o ambiente;
- os scripts de deploy pelo Git;
- cada regra de firewall, e a ativação do firewall;
- os canais de alerta, os armazenamentos remotos e o relay de e-mail, que decidem para onde vão os alertas, os backups e os e-mails do servidor;
- as diretivas próprias do servidor web de um site e um proxy reverso para um endereço deste servidor, tirados do backup do site, como **Diretivas próprias do servidor web de (site)** e **Proxy reverso de (site) para este servidor**. Sem a marcação, o site é restaurado sem as diretivas, e um site cujo proxy não foi aprovado não é criado.

Marque só o que você reconhece. Os próprios sites são restaurados com as regras de [Backups encontrados em um armazenamento](#found-backups): os arquivos deles nunca trazem links simbólicos, e os bancos de dados precisam ser deles mesmos.

## Backups encontrados em um armazenamento {#found-backups}

Qualquer pessoa que pode gravar no armazenamento pode colocar um arquivo ali, ou substituir um: os outros usuários da conta do armazenamento, o provedor ou alguém que conseguiu as chaves dela. Por isso o painel restaura um backup que encontrou em um armazenamento (e que você adicionou à lista) com menos permissões do que os backups que ele mesmo fez, que têm um checksum registrado desde que foram feitos:

- **Bancos de dados.** Só são restaurados os bancos de dados que o manifesto do backup lista. Um backup de site restaura só os bancos de dados do próprio site e os que ainda não existem neste servidor: um dump de um banco de dados que pertence a outro site, ou a nenhum site, interrompe a restauração antes de qualquer alteração, com o nome do banco de dados e o dono dele no log. Se a cópia do backup tiver de substituí-lo, exclua antes esse banco de dados na página **Bancos de dados**. Um backup de banco de dados restaura só o próprio banco de dados.
- **As diretivas próprias do servidor web do site** (diretivas personalizadas do Nginx, Apache ou OpenLiteSpeed, das configurações do servidor web do site) entram como estão na configuração do servidor web: elas podem executar um programa como root (um `CustomLog` do Apache para um programa) ou ler os arquivos de outro site (um `alias` do Nginx). A caixa de diálogo de restauração as mostra, e elas só são usadas se você marcar **Usar estas diretivas**. Caso contrário, o site é criado sem elas, e o log as mostra para você adicionar as que precisar.
- **Sites de proxy reverso** que encaminham para um endereço link-local ou para um endereço de metadados da nuvem não são criados: crie esse site à mão e depois restaure. Um que encaminha para este próprio servidor (`localhost` ou um dos endereços dele), como um proxy na frente de um app que roda aqui, só é criado se você marcar **Recriar este proxy para um endereço deste servidor** na janela de restauração, o que aprova esse mesmo endereço. Sem a marcação, a restauração para antes de mudar qualquer coisa e diz por quê.
- **Pastas.** Os arquivos do root passam a ser do dono da pasta, os bits setuid e setgid são removidos, e os links simbólicos que apontam para fora da pasta ficam de fora; o log os lista.
- **Apps.** Só os dados do app voltam, como em todo backup de app: veja [Backups de apps](./backups#app-backups).
- **Criptografia.** Um arquivo cujo nome termina em `.enc` precisa estar criptografado: um arquivo compactado sem criptografia com esse nome é recusado, porque o painel nunca envia um assim. Em um armazenamento que criptografa, um backup sem criptografia é marcado como **Sem criptografia** em **Encontrar backups**: ele foi enviado antes de a criptografia ser ativada, ou por outra pessoa. Adicioná-lo pede sua confirmação.

Para um backup encontrado em um armazenamento, a caixa de diálogo de restauração mostra o que o manifesto dele configura antes de você confirmar: os bancos de dados e, para um site que não existe aqui, os aliases, o endereço do proxy reverso, o comando de início, o ambiente de execução, a porta e as regras de reescrita. Se a cópia estiver criptografada com uma frase secreta diferente da do armazenamento, informe-a e selecione antes **Ler o backup**.

## Restaurar um site que não existe aqui {#restoring-a-website-that-doesn-t-exist-here}

Quando o site de um backup não existe neste servidor, a janela de restauração avisa, e a restauração o cria:

- com o mesmo domínio e os mesmos aliases. Se um alias já for de outro site, o site é criado sem os aliases;
- com a mesma versão do PHP, ou a mais nova instalada aqui, com um aviso no log;
- marcado como WordPress (ou a outra aplicação), com as regras de reescrita e as diretivas próprias do servidor web, quando o backup as tem. Para um backup encontrado em um armazenamento, as diretivas só são usadas se você aprová-las na caixa de diálogo de restauração (veja [Backups encontrados em um armazenamento](#found-backups));
- com os arquivos, que passam a pertencer ao usuário do novo site;
- com os bancos de dados e os usuários deles. Os backups feitos pela v0.24.0 e posteriores guardam a senha de cada usuário do banco de dados, por isso a configuração do próprio site (`wp-config.php` e semelhantes) continua funcionando. Com um backup mais antigo, o usuário recebe uma nova senha: o WordPress a recebe no `wp-config.php` automaticamente; para outros softwares, copie-a de **Bancos de dados**.

O que não está no backup de um site e, portanto, não é criado de novo: o certificado SSL (obtenha um novo na aba **SSL / HTTPS** do site assim que o DNS dele apontar para o novo servidor), as tarefas cron, as contas SFTP, os programas em segundo plano, o redirecionamento do site inteiro e as outras configurações do site (backups feitos pelo Nefo 0.28 ou posterior trazem de volta as pastas protegidas por senha e as regras de redirecionamento). Um backup das **Configurações do painel** tem tudo isso: veja [Mover um servidor inteiro](#move-a-whole-server).

Os backups feitos pelo Nefo 0.24.1 ou posterior registram o tipo de cada site: um site de app (Node.js, Python, Java) é criado de novo com o runtime, o comando de início, a porta e o limite de memória, e um site de proxy reverso, com o endereço e as opções. Instale antes o runtime do app na página **Software**; se ele faltar, a restauração para e avisa. Os backups feitos por versões mais antigas só registram a versão do PHP, e um site assim é criado de novo como um site estático: crie-o antes com o mesmo domínio e o mesmo tipo (veja [Sites](./websites#create-a-website)) e depois restaure; a restauração então só substitui os arquivos e os bancos de dados dele.

Uma restauração nunca substitui um site sem a confirmação: você digita o domínio na janela, exista o site ou não. Restaurar por cima de um site que existe substitui os arquivos e os bancos de dados dele, como sempre.

::: tip
O backup de um site guarda as senhas dos usuários dos bancos de dados dele, ao lado dos arquivos e dos dumps. Trate os backups como algo tão sensível quanto o próprio site. Criptografar as cópias remotas as mantém ilegíveis no armazenamento.
:::

## Outros tipos de backup {#other-kinds-of-backups}

| Tipo | Em um novo servidor |
|---|---|
| **Banco de dados** | Criado de novo se não existir, com a senha do usuário dele tirada do backup, quando o backup a tem |
| **Pasta** | Criada de novo se não existir |
| **App** | Instale antes o app pela loja de aplicativos (as imagens dele são baixadas de novo) e depois restaure |
| **Configurações do painel** | Lista o que configuraria aqui e aplica o que você marcar: veja [Mover um servidor inteiro](#move-a-whole-server) |

## Descriptografar uma cópia manualmente {#decrypt-a-copy-by-hand}

Você também pode baixar um arquivo de backup do armazenamento por conta própria: pelo console do S3, com um cliente SFTP ou pelo Google Drive no navegador. Uma cópia criptografada (`.tar.gz.enc`) só precisa da frase secreta. Descriptografe-a com o programa `nefo`, em qualquer servidor Linux onde ele esteja instalado:

```sh
nefo decrypt-backup example.com_20261126-030000.tar.gz.enc
```

Ele pede a frase secreta e grava `example.com_20261126-030000.tar.gz` ao lado. Veja [Linha de comando](./cli#nefo-decrypt-backup).

O arquivo compactado tem os arquivos do site em `files/` e os dumps dos bancos de dados em `databases/`. Descompacte-o com `tar xzf`.

## Formato das cópias criptografadas {#format-of-encrypted-copies}

Para referência, e para descriptografar uma cópia sem o Nefo. Todos os números são big-endian.

| Deslocamento | Tamanho | Conteúdo |
|---|---|---|
| 0 | 7 | `NEFOENC` (ASCII) |
| 7 | 1 | Versão do formato: 1 |
| 8 | 1 | Derivação de chave: 1 = scrypt |
| 9 | 1 | Custo do scrypt, log2(N): 16 |
| 10 | 1 | r do scrypt: 8 |
| 11 | 1 | p do scrypt: 1 |
| 12 | 1 | Cifra: 1 = AES-256-GCM |
| 13 | 1 | log2(tamanho do bloco): 16, para 64 KiB |
| 14 | 2 | Zero |
| 16 | 32 | Salt, aleatório para cada arquivo |
| 48 | 12 | Verificação da chave |
| 60 | 4 | CRC-32 (IEEE) dos bytes 0 a 59 |

- scrypt(frase secreta, salt, N, r, p) gera 44 bytes. Os bytes 0–31 são a chave AES-256; os bytes 32–43 precisam ser iguais à verificação da chave, caso contrário a frase secreta está errada.
- Depois do cabeçalho de 64 bytes vêm os blocos. O arquivo compactado é cortado em pedaços do tamanho do bloco. O último pedaço é menor, possivelmente vazio, por isso há sempre tamanho ÷ bloco + 1 pedaços (arredondado para baixo, mais um).
- Cada pedaço é selado com AES-256-GCM, com o cabeçalho de 64 bytes como dados adicionais e o nonce: o número do pedaço a partir de 0 (8 bytes), 3 bytes zero e depois `01` para o último pedaço e `00` para os outros. Ele é guardado como o texto cifrado seguido da tag de 16 bytes.
- O tamanho do arquivo é 64 + tamanho + 16 × (tamanho ÷ 65536 + 1).
