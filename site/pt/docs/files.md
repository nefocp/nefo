---
title: Arquivos
description: Navegue, edite, envie, baixe, pesquise, copie, mova, compacte e extraia arquivos no navegador, pré-visualize imagens e mídia, meça o tamanho de pastas, altere proprietários, corrija as permissões de um site e restaure itens excluídos da lixeira.
---

# Arquivos

A página **Arquivos** do Nefo é um gerenciador de arquivos no navegador: navegue, edite arquivos de texto de até 2 MB, pré-visualize imagens, vídeo e áudio, envie até 4 GB de cada vez, baixe, busque um arquivo a partir de uma URL, pesquise por nome ou conteúdo, copie e mova vários itens de uma vez, compacte e extraia, meça o tamanho de pastas, altere proprietários e corrija o proprietário e as permissões de um site, e restaure itens excluídos de uma lixeira de 30 dias. Dentro da pasta de um site, ele trabalha como o usuário do site e não consegue sair da pasta.

Esta página trata de cada um desses pontos. O painel roda como root, por isso ela também explica aonde você pode ir e o que ele se recusa a alterar.

## Como se localizar {#find-your-way}

O gerenciador de arquivos abre em `/var/www`, onde cada site tem a sua pasta, `/var/www/example.com`.

- Selecione o nome de uma pasta para abri-la. **Subir** vai para a pasta acima e **Atualizar** lê a pasta de novo.
- Cada parte do caminho no topo é clicável. O botão da casa (**Sites**) leva você de volta a `/var/www`.
- Para ir direto a qualquer pasta, selecione o botão do lápis (**Digitar um caminho**), digite um caminho absoluto como `/etc/nginx` e selecione **Ir**.
- A tabela mostra **Nome**, **Tamanho**, **Permissões**, **Proprietário** e **Modificado**. Uma pasta com mais de 5.000 itens mostra só os primeiros 5.000.

## Aonde você pode chegar {#what-you-can-reach}

Fora das pastas dos sites, você trabalha como root no sistema de arquivos inteiro.

Dentro da pasta de um site, `/var/www/example.com`, cada operação fica restrita a essa pasta, e um selo com o domínio aparece ao lado do caminho:

- Os caminhos não conseguem subir para fora com `..`, e os links simbólicos não conseguem apontar para fora da pasta. Um site invadido que plante um link para `/etc` não consegue enganar o painel para mexer em arquivos do sistema.
- Os novos arquivos e pastas pertencem ao usuário do site, para que o PHP dele possa usá-los.
- Copiar, mover, compactar ou extrair entre a pasta de um site e qualquer outra pasta é recusado. Baixe o arquivo e envie-o para onde você precisa.
- Enquanto os [arquivos do site estiverem bloqueados](./website-protection#lock-a-website-s-files), você só pode alterar as pastas graváveis dele e as pastas `tmp` e `logs`. No resto da pasta do site, o gerenciador de arquivos recusa, com uma mensagem de que os arquivos estão bloqueados. Ele também não altera nada através de um link simbólico ali, já que o usuário do site poderia colocar em uma pasta gravável um link que aponte para uma pasta bloqueada.

Estas pastas não podem ser excluídas, renomeadas nem ter as permissões alteradas:

- `/`, `/bin`, `/boot`, `/dev`, `/etc`, `/home`, `/lib`, `/lib64`, `/opt`, `/proc`, `/root`, `/run`, `/sbin`, `/srv`, `/sys`, `/tmp`, `/usr`, `/var`;
- `/var/www`, `/var/lib`, `/var/log`, `/var/lib/nefo` e `/etc/nefo`;
- a própria pasta de cada site, como `/var/www/example.com` (os arquivos dentro dela podem ser alterados);
- a pasta da lixeira, `/var/lib/panel-trash`, e as pastas que a contêm.

## Editar um arquivo {#edit-a-file}

1. Selecione o nome do arquivo. Ele abre no editor.
2. Faça as alterações. Ctrl+S salva, e a tecla Tab insere uma tabulação.
3. Selecione **Salvar** e depois **Fechar**.

O editor abre arquivos de texto de até 2 MB. Arquivos binários e arquivos maiores são recusados: baixe-os. FIFOs e outros arquivos especiais também são recusados, mesmo quando um arquivo é trocado por um deles enquanto abre. Um arquivo salvo mantém as permissões e o proprietário. Se você fechar o editor com alterações não salvas, o painel pergunta antes.

Para criar um arquivo, selecione **Novo arquivo**, informe um nome em **Nome do novo arquivo** e selecione **OK**. Para criar uma pasta, selecione **Nova pasta**. Os novos arquivos recebem as permissões `0644`, e as novas pastas, `0755`.

## Pré-visualizar imagens, vídeo e áudio {#preview-images-video-and-audio}

Selecione o nome de um arquivo de imagem, vídeo ou áudio, ou abra o menu dele e selecione **Pré-visualizar**. A pré-visualização abre em uma janela com um botão **Baixar**.

| Tipo | Extensões | Maior arquivo |
|---|---|---|
| Imagens | `.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.avif`, `.bmp`, `.ico` | 20 MB |
| Desenhos SVG | `.svg` | 2 MB |
| Vídeo | `.mp4`, `.m4v`, `.webm`, `.ogv` | 4 GB |
| Áudio | `.mp3`, `.m4a`, `.ogg`, `.oga`, `.opus`, `.wav`, `.flac` | 4 GB |

- Vídeo e áudio tocam no navegador, que busca só as partes de que precisa, então você pode pular para qualquer ponto de um arquivo grande.
- Um arquivo SVG pode conter scripts. O painel o mostra só como imagem, do jeito que uma página web mostra uma imagem, e nada dentro dele é executado. Aberto sozinho, ele é baixado, nunca mostrado como uma página do painel. Para editar um arquivo SVG, abra o menu dele e selecione **Editar**.
- Cada extensão tem um tipo de conteúdo fixo, e o painel avisa o navegador para não adivinhar outro, então uma página web renomeada para `.png` nunca é executada.
- Arquivos PDF e outros documentos não são pré-visualizados: baixe-os.

## Enviar arquivos {#upload-files}

1. Abra a pasta para a qual você quer enviar.
2. Selecione **Enviar** e escolha um ou mais arquivos.
3. Se já existir um arquivo com o mesmo nome, o painel pergunta antes de substituí-lo.

Uma barra de progresso mostra o envio. Um envio pode ter até 4 GB no total. Os arquivos enviados recebem as permissões `0644`. Dentro da pasta de um site, eles pertencem ao usuário do site; nas outras, ao root.

## Baixar um arquivo {#download-a-file}

Abra o menu de um arquivo e selecione **Baixar**. Só arquivos podem ser baixados, não FIFOs ou outros arquivos especiais. Para baixar uma pasta, compacte-a antes.

## Baixar de uma URL {#download-from-a-url}

O servidor pode buscar um arquivo na internet direto para uma pasta, sem passar pelo seu computador.

1. Abra a pasta de destino e selecione **Baixar de uma URL**.
2. Informe o **Endereço do arquivo (URL)** e selecione **Baixar**.
3. Um log mostra o progresso. Você pode selecionar **Ocultar (o download continua)**.

As regras:

- Só endereços `http` e `https`, com no máximo 5 redirecionamentos.
- Arquivos de até 2 GB.
- O painel nunca baixa da rede do próprio servidor: endereços de loopback, privados e link-local (como `127.0.0.1`, `10.x.x.x` e `169.254.169.254`) e os próprios endereços do servidor são recusados. Isso é conferido de novo a cada redirecionamento.
- O nome do arquivo vem do servidor ou da URL. Um arquivo existente nunca é substituído: o painel acrescenta ` (1)`, ` (2)` e assim por diante.
- O arquivo pertence ao proprietário da pasta, com as permissões `0640`.

## Pesquisar {#search}

1. Abra a pasta em que você quer pesquisar.
2. Digite na caixa de pesquisa (**Pesquisar nesta pasta**) e pressione Enter.
3. Na janela, ajuste **O nome contém**. Para pesquisar texto dentro dos arquivos, marque **Pesquisar também dentro dos arquivos** e preencha **Texto no arquivo**.
4. Selecione **Pesquisar**.

Maiúsculas e minúsculas são tratadas da mesma forma. Selecione um resultado para abrir a pasta dele. Um arquivo de texto também abre no editor.

Os limites evitam que uma única pesquisa ocupe o servidor:

| Limite | Valor |
|---|---|
| Itens examinados | 20.000 |
| Resultados | 200 |
| Tempo | 20 segundos |
| Pesquisa de texto | Pula arquivos binários e arquivos com mais de 2 MB |
| Tamanho da busca | 200 caracteres |

Os links simbólicos são listados, mas nunca seguidos. Uma pesquisa a partir de `/` pula `/proc`, `/sys` e `/dev`. Quando um limite é atingido, o painel avisa: pesquise em uma pasta menor ou use palavras mais precisas.

## Compactar e extrair {#compress-and-extract}

### Compactar {#compress}

1. Marque os arquivos e as pastas a empacotar.
2. Selecione **Compactar** na barra de seleção.
3. Informe o **Nome do arquivo compactado (.zip ou .tar.gz)** e selecione **OK**.

O arquivo compactado é criado na pasta atual. Os links simbólicos e os arquivos especiais ficam de fora.

### Extrair {#extract}

1. Abra o menu de um arquivo compactado e selecione **Extrair**.
2. O campo contém a pasta atual. Mude-o para extrair em outro lugar e depois selecione **OK**.

O painel extrai arquivos compactados `.zip`, `.tar.gz`, `.tgz` e `.tar`:

- Os arquivos existentes com o mesmo nome são sobrescritos.
- Os links simbólicos e os arquivos especiais do arquivo compactado são pulados.
- Nada é gravado através de um link simbólico: se uma pasta dos caminhos do arquivo compactado for um link simbólico no servidor, a extração para com uma mensagem, e um arquivo que o arquivo compactado traz substitui um link simbólico com o mesmo nome em vez de gravar onde ele aponta. Dentro da pasta de um site, a pasta de destino também não pode ser um link simbólico.
- Em um site com os [arquivos bloqueados](./website-protection#lock-a-website-s-files), cada arquivo e pasta que o arquivo compactado cria precisa estar em uma pasta gravável.
- Os arquivos recebem as permissões `0644`, ou `0755` quando eram executáveis. Eles pertencem ao usuário do site dentro da pasta de um site, e ao root nas outras.
- Arquivos compactados com mais de 20 GB de conteúdo ou mais de 500.000 arquivos são recusados.

Compactar e extrair rodam como tarefas com um log ao vivo, por isso continuam se você sair da página.

## Copiar e mover {#copy-and-move}

1. Marque os itens e selecione **Copiar** ou **Mover** na barra de seleção. Uma barra mostra o que você escolheu e continua lá enquanto você abre outras pastas.
2. Abra a pasta de destino e selecione **Copiar aqui** ou **Mover para cá**. O botão com o X cancela.
3. Se já houver itens com os mesmos nomes, o painel pergunta o que fazer com eles:
   - **Pular**: o que já está lá fica como está, e estes itens ficam de fora;
   - **Substituir**: o que já está lá vai para a lixeira, de onde pode ser restaurado;
   - **Manter ambos**: os novos itens recebem um nome livre, como `name (1)`.

Copiar e mover rodam como tarefas com log ao vivo, então continuam se você sair da página. As regras:

- Dentro da pasta de um site, as cópias pertencem ao usuário do site e mantêm as permissões e as datas de modificação. Fora das pastas de sites, as cópias do root mantêm também os proprietários.
- Links simbólicos são copiados como links e nunca seguidos. Dentro da pasta de um site, um link só é copiado quando aponta para dentro dessa pasta. Os outros links ficam de fora e aparecem no log.
- Dentro da pasta de um site, o painel copia só o que o usuário do site conseguiria ler por conta própria. Um arquivo que também é um hard link para um arquivo que não é do site, como `/etc/shadow`, fica de fora, assim como FIFOs e outros arquivos especiais.
- Mover no mesmo disco apenas renomeia os itens. Mover para outro disco copia os itens e depois exclui os originais, e só quando tudo foi copiado.
- Copiar ou mover entre a pasta de um site e qualquer outra pasta, ou uma pasta para dentro de si mesma, é recusado, assim como mover as pastas próprias de um site. Uma cópia que precisa de mais espaço do que o disco tem livre é recusada antes de começar. Cada cópia ou movimentação aceita até 1.000 itens selecionados.

## Renomear ou mover {#rename-or-move}

Abra o menu de um item e selecione **Renomear**, depois informe o novo nome e selecione **OK**. O novo nome é lido em relação à pasta atual, por isso um caminho como `old/index.html` ou `../index.html` move o item dentro do mesmo site ou da mesma parte do servidor.

## Tamanho das pastas {#folder-sizes}

Selecione **Tamanho das pastas** na barra de ferramentas para medir a pasta atual e cada pasta dentro dela. A coluna **Tamanho** passa a mostrar o tamanho de cada pasta, e uma linha acima da tabela mostra o total, com o número de arquivos e pastas. Para medir uma pasta, abra o menu dela e selecione **Calcular tamanho**.

- Os tamanhos são o espaço em disco que os arquivos ocupam, como o `du` conta: um arquivo com vários hard links conta uma vez.
- Links simbólicos nunca são seguidos, e a medição fica em um só disco. Pontos de montagem dentro da pasta, como montagens bind e outros discos, ficam de fora e são citados na linha acima da tabela, então nada é contado duas vezes. A partir de `/`, ela também pula `/proc`, `/sys`, `/dev` e `/run`.
- Ela roda com a menor prioridade de CPU e uma prioridade de disco baixa, uma pasta por vez, e para após 1.000.000 de itens ou 30 segundos. O tamanho então começa com `≥`.

Para ver o que ocupa o espaço no servidor inteiro, use [**Uso do disco**](./os#disk-usage) na página **Sistema**.

## Mudar as permissões {#change-permissions}

Selecione as permissões de um item na coluna **Permissões**, ou abra o menu dele e selecione **Permissões**. Informe o novo valor em octal, por exemplo `0644` para arquivos ou `0755` para pastas, e selecione **OK**.

Os valores vão até `0777`. Os bits setuid, setgid e sticky não podem ser definidos aqui.

A coluna **Proprietário** mostra o proprietário e o grupo.

## Alterar o proprietário {#change-the-owner}

Dentro da pasta de um site, os itens podem pertencer ao usuário do site ou ao root:

1. Marque os itens e selecione **Proprietário** na barra de seleção, ou abra o menu de um item e selecione **Proprietário**.
2. Escolha o usuário do site ou **root**. Para pastas, marque **Também tudo o que há dentro das pastas** para alterar também o conteúdo delas.
3. Selecione **Alterar proprietário**.

- Com o usuário do site como proprietário, o PHP, os apps do site e a conta SFTP dele podem alterar os itens. As pastas em que o site grava, como uploads e caches, precisam disso.
- Com **root** como proprietário, o grupo do site é mantido, então o site ainda pode ler os itens quando as permissões deixam o grupo ler, mas não pode alterá-los.
- Um link simbólico é alterado ele mesmo, nunca aquilo para onde aponta. Um arquivo que também é um hard link para um arquivo que não é do site fica como está, assim como FIFOs e outros arquivos especiais.

Fora das pastas de sites, o gerenciador de arquivos não muda proprietários. Use o [terminal](./system#terminal) para isso.

## Corrigir o proprietário e as permissões {#fix-ownership-and-permissions}

Depois de enviar arquivos como root por SSH, ou de um plugin colocar `777` nas pastas dele, os arquivos de um site podem ficar com o proprietário ou as permissões errados. Em qualquer pasta do site, selecione **Corrigir permissões** na barra de ferramentas e confirme com **Corrigir**. Tudo na pasta do site recebe o proprietário e as permissões que o painel dá a um site novo:

| O quê | Permissões |
|---|---|
| A pasta do site, `public` e `logs` | `750` |
| `tmp` | `700` |
| Outras pastas | `750` |
| Arquivos | `640`, ou `750` para programas |
| `wp-config.php`, `.env` e arquivos que só o usuário do site podia ler | `600` |

- O usuário do site é dono de tudo, para que o PHP e a conta SFTP dele possam atualizar o site. O servidor web lê os arquivos pelo grupo do site. Ninguém mais pode lê-los.
- A permissão de escrita do grupo e dos outros é removida, então uploads com `777` passam a `750`. Um arquivo que só o dono podia ler continua privado, e um arquivo sem permissão de escrita para o dono continua somente leitura, como o `settings.php` do Drupal.
- Links simbólicos nunca são seguidos: um link muda só o próprio proprietário. Arquivos que também são hard links para arquivos que não são do site, FIFOs e outros arquivos especiais ficam como estão e aparecem no log.
- Quando os [arquivos do site estão bloqueados](./website-protection#lock-a-website-s-files), o painel os desbloqueia para a alteração e os bloqueia de novo.
- Um app instalado pelas primeiras versões do painel guarda os dados do contêiner na pasta `data` do site. Essa pasta fica como está.

A alteração roda como uma tarefa com log ao vivo. Em um site grande, pode levar alguns minutos.

## Excluir arquivos e a lixeira {#delete-files-and-the-trash}

1. Marque os itens, ou abra o menu de um deles, e selecione **Excluir**.
2. Por padrão, os itens vão para a lixeira: selecione **Mover para a lixeira**.
3. Para não passar pela lixeira, marque **Excluir definitivamente (sem passar pela lixeira)** e selecione **Excluir definitivamente**.

::: danger
Os itens excluídos definitivamente, inclusive as pastas com todo o seu conteúdo, não podem ser recuperados.
:::

### Restaurar da lixeira {#restore-from-the-trash}

1. Abra uma pasta do site cujos arquivos você quer de volta, ou qualquer pasta fora dos sites para o resto do servidor.
2. Selecione **Lixeira**.
3. Selecione **Restaurar** ao lado do item.

Cada site tem a sua própria lixeira, e o resto do servidor compartilha uma. O item volta para o caminho de onde veio, com o proprietário e as permissões dele. As pastas acima que faltarem são criadas. Se agora houver outra coisa nesse caminho, a restauração é recusada: tire-a de lá antes.

Na lixeira, você também pode **Excluir** um item para sempre, ou selecionar **Esvaziar a lixeira**. A lista mostra os 1.000 itens excluídos mais recentemente.

### Por quanto tempo os itens ficam {#how-long-items-stay}

Os itens ficam na lixeira por **30 dias**. O painel confere a cada hora e remove para sempre os itens mais antigos.

- A lixeira fica em `/var/lib/panel-trash/<domain>`, ou em `/var/lib/panel-trash/_server` para o resto do servidor. Só o root pode lê-la, por isso o usuário de um site não consegue chegar aos arquivos excluídos dele.
- Os itens na lixeira continuam ocupando espaço em disco. Exclua definitivamente os arquivos muito grandes.
- Um item com mais de 1 GB que fica em um disco diferente do da lixeira não pode ser movido para lá. Exclua-o definitivamente.
- Excluir um site também exclui a lixeira dele.
