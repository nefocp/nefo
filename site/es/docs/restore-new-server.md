---
title: Restaurar en un servidor nuevo
description: Encuentra las copias de seguridad de tu almacenamiento S3, SFTP o Google Drive desde un servidor Nefo nuevo, restaura con sus bases de datos los sitios web que todavía no existen en él, traslada un servidor entero con los ajustes del panel y descifra a mano una copia de seguridad.
---

# Restaurar en un servidor nuevo

Si pierdes un servidor, un servidor nuevo con Nefo puede encontrar las copias de seguridad de tu almacenamiento remoto (compatible con S3, SFTP o Google Drive) con **Buscar copias de seguridad** y restaurarlas. Un sitio web que no existe en el servidor nuevo se vuelve a crear a partir de su copia de seguridad, con su dominio, sus alias, su versión de PHP, sus archivos y sus bases de datos. Esto funciona a partir de v0.24.0.

Con una copia de seguridad de los **Ajustes del panel** junto a las de los sitios web, el servidor nuevo también recibe los ajustes y certificados de los sitios web, las tareas cron, los programas en segundo plano, las claves SFTP, las reglas del firewall y lo demás, en una sola tarea: consulta [Trasladar un servidor entero](#move-a-whole-server).

Esta página trata de cómo encontrar las copias de seguridad, cómo trasladar un servidor entero, qué crea una restauración y qué no, los demás tipos de copias de seguridad y cómo descifrar una copia a mano. Para las copias de seguridad en general, consulta [Copias de seguridad](./backups).

## Qué necesitas {#what-you-need}

- los datos de acceso del almacenamiento: el bucket y sus claves, la cuenta SFTP o un cliente OAuth de Google del mismo proyecto de Google Cloud;
- la frase de contraseña, si las copias están cifradas;
- un servidor con Nefo, un servidor web, las versiones de PHP que usan tus sitios web y MariaDB o MySQL (consulta [Primeros pasos](./first-steps#set-up-the-server)).

## ¿Cómo restauro un sitio web en un servidor nuevo? {#restore-on-another-server}

1. Instala Nefo en el servidor nuevo y luego el servidor web, PHP y MariaDB (consulta [Primeros pasos](./first-steps)).
2. Ve a **Copias de seguridad** → **Almacenamiento remoto** y configura el mismo almacenamiento: el mismo bucket y la misma carpeta, el mismo servidor SFTP y carpeta, o la misma carpeta de Google Drive. Para Google Drive, usa el mismo proyecto de Google Cloud (consulta [Google Drive](./backups#google-drive)). Marcar **Cifrar las copias de seguridad antes de subirlas** con la frase de contraseña anterior es opcional: también puedes escribir la frase de contraseña en el paso 4.
3. Selecciona **Buscar copias de seguridad** en la fila del almacenamiento. El panel enumera los archivos de copia de seguridad del almacenamiento que no están en su lista de copias de seguridad y lee el principio de cada uno (su `manifest.json`): qué respalda, cuándo se hizo, su tamaño, la versión de PHP y las bases de datos, y para un sitio web su dirección de proxy inverso, el comando de inicio de su app y sus propias directivas del servidor web. No descarga el resto.
4. Si algunas copias de seguridad cifradas no se abren con la frase de contraseña del almacenamiento, escribe la frase con la que se subieron y selecciona **Leerlas**.
5. Selecciona **Agregar a la lista** en una copia de seguridad, o **Agregar todas a la lista (…)**, con el número de copias de seguridad que el panel pudo leer. Nada cambia en el servidor: las copias de seguridad están ahora en la lista de **Copias de seguridad**, guardadas solo en el almacenamiento. En un almacenamiento que cifra, una copia de seguridad sin cifrar se marca como **Sin cifrar**, y agregarla pide que lo confirmes (consulta [Copias de seguridad encontradas en un almacenamiento](#found-backups)).
6. Restaura cada una con **Restaurar**, como en [Restaurar una copia de seguridad](./backups#restore-a-backup). **Restaurar** en la lista de copias encontradas hace los pasos 5 y 6 de una vez.

Una copia de seguridad que el panel no puede leer se queda en la lista con el motivo, como una frase de contraseña incorrecta, un archivo dañado o un manifiesto que nombra un sitio web distinto de la carpeta en la que está. **Volver a buscar** lee de nuevo el almacenamiento.

Las copias de seguridad encontradas en un almacenamiento no tienen ninguna suma de verificación registrada en la lista, ni la tendrán nunca: cada restauración lee todo el archivo comprimido una vez antes de cambiar nada, así que un archivo dañado se rechaza. El panel no puede saber quién las hizo, así que las restaura con menos permisos que sus propias copias: consulta [Copias de seguridad encontradas en un almacenamiento](#found-backups).

## Trasladar un servidor entero {#move-a-whole-server}

La copia de seguridad de un sitio web recupera el sitio, sus archivos y sus bases de datos. Una copia de seguridad de los **Ajustes del panel** (consulta [Ajustes del panel](./backups#panel-settings)) recupera lo que el panel configuró a su alrededor: el software, los ajustes y certificados de los sitios web, las claves SFTP, el despliegue con Git, las tareas cron, los programas en segundo plano, las reglas del firewall, las alertas, los almacenamientos y las programaciones de copias de seguridad. Con ambas en el mismo almacenamiento, un servidor nuevo toma el relevo del anterior en una sola tarea, a partir de v0.27.0.

### En el servidor anterior {#on-the-old-server}

1. Configura un almacenamiento remoto con **Cifrar las copias de seguridad antes de subirlas** (consulta [Almacenamiento remoto](./backups#remote-storage)).
2. Agrega una programación para **Todos los sitios web** con **Subir también al almacenamiento remoto**, y otra para **Ajustes del panel**, que también se suba (consulta [Copias de seguridad automáticas](./backups#automatic-backups)). Las bases de datos vinculadas a un sitio web están en su copia de seguridad; agrega **Todas las bases de datos** para las que no pertenecen a ningún sitio web.
3. Justo antes de un traslado planificado, selecciona **Hacer copia ahora** para **Ajustes del panel** y para los sitios web que cambiaron desde su última copia, con **Subir también al almacenamiento remoto**.

### En el servidor nuevo {#on-the-new-server}

1. Instala Nefo (consulta [Instalar](./install)). El servidor web, PHP y el resto del software pueden venir de la copia de seguridad.
2. Ve a **Copias de seguridad** → **Almacenamiento remoto** y configura el mismo almacenamiento, con la frase de contraseña anterior si las copias están cifradas.
3. Selecciona **Buscar copias de seguridad** en su fila. La copia de los ajustes del panel aparece con el nombre de host del servidor anterior y el texto **Los ajustes del panel de ese servidor: restáuralos para trasladar ese servidor aquí.** También aparecen las copias de los sitios web; no hace falta agregarlas.
4. Selecciona **Restaurar** en la copia de los ajustes del panel. El diálogo **Trasladar (servidor anterior) a este servidor** la lee y muestra lo que configuraría aquí, grupo por grupo, en el orden en que la restauración lo aplica.
5. Revisa las marcas (consulta [Qué muestra el diálogo](#what-the-dialog-lists)). Los elementos señalados con **Revísalo** ejecutan comandos, cambian el firewall o deciden adónde van los datos y las alertas: léelos antes de marcarlos.
6. Escribe el nombre de host del servidor anterior y selecciona **Trasladar aquí**.

El traslado se ejecuta como una sola tarea, con su progreso en el registro. Primero instala el software marcado, luego restaura cada sitio web marcado desde su copia más reciente en el almacenamiento y después aplica los ajustes de los sitios web, las tareas cron, los programas en segundo plano, el firewall, los servicios del panel y las programaciones. Un elemento que falla se anota en el registro y los demás siguen; la última línea dice cuántos elementos se aplicaron y cuáles fallaron. Instalar software y restaurar sitios web grandes tarda lo mismo que hacerlo a mano.

Volver a restaurar más adelante la copia de los ajustes del panel es seguro: lo que ya se aplicó aparece como **Ya está aquí**, y puedes marcar lo que dejaste fuera la primera vez.

La cuenta de administrador no está en la copia de seguridad: el servidor nuevo conserva su propio administrador, su contraseña, su clave de dos factores, sus claves de API, su puerto y su ruta de entrada.

### Qué muestra el diálogo {#what-the-dialog-lists}

Cada elemento tiene un estado. Solo se pueden marcar los elementos con el estado **Nuevo**:

| Estado | Significado |
|---|---|
| **Nuevo** | Todavía no está en este servidor. Viene marcado, salvo los elementos señalados con **Revísalo** en una copia encontrada en un almacenamiento y los ajustes de un sitio web que ya existe aquí |
| **Ya está aquí** | Este servidor ya lo tiene, así que el traslado lo omite |
| **El sitio no está aquí** | Pertenece a un sitio web que no está en este servidor y que este traslado no restaura |
| **Sin copia** | No hay ninguna copia de seguridad del sitio web en el almacenamiento. Selecciona **Buscar copias de seguridad** en el almacenamiento y vuelve a abrir el diálogo |
| **Rechazado** | El traslado nunca lo aplica; la línea de abajo dice por qué |
| **A mano** | El panel no puede configurarlo a partir de la copia de seguridad; la línea de abajo dice qué hacer |
| **No disponible aquí** | Este servidor no puede tenerlo, como un software que su sistema no ofrece |

Qué hace cada grupo en el servidor nuevo:

| Grupo | Qué hace el traslado |
|---|---|
| **Software** | Instala el servidor web, las versiones de PHP, las bases de datos, Redis, las versiones de Node.js y Docker como en la página **Software**. Un servidor con otro servidor web lo conserva, y sus sitios web se configuran para ese servidor web |
| **Sitios web** | Restaura cada sitio web desde su copia más reciente en el almacenamiento que guarda la copia de los ajustes del panel, como se describe en [Restaurar un sitio web que no existe aquí](#restoring-a-website-that-doesn-t-exist-here). Un sitio web que ya existe aquí se omite. El sitio web de una aplicación Docker aparece como **A mano**: instala la aplicación desde la tienda de aplicaciones y luego restaura su copia de seguridad de aplicación |
| **Certificados** | Instala cada certificado con su clave privada, antes de los ajustes que lo necesitan (la redirección a HTTPS y HSTS). Este servidor renueva un certificado de Let's Encrypt desde 30 días antes de que caduque, una vez que el DNS del sitio web apunta aquí. Un certificado caducado aparece como **Rechazado** |
| **Ajustes de los sitios** | Los límites de PHP, el registro de PHP lento y el límite de tiempo, la protección con contraseña, las redirecciones, HTTPS, la caché de páginas, la protección, las direcciones bloqueadas y la comprobación de caducidad del dominio cuando dejaba fuera el sitio. Para un sitio web que ya existe aquí, empiezan sin marcar, así que sus ajustes actuales se mantienen salvo que los marques |
| **Cuentas SFTP** | Activa SFTP con las mismas claves, así que las mismas claves privadas pueden iniciar sesión. Las contraseñas no se trasladan: una cuenta que solo iniciaba sesión con contraseña aparece como **Rechazado**; pon una contraseña nueva en la pestaña **SFTP** del sitio web |
| **Despliegue con Git** | El mismo repositorio, la misma rama, carpeta y script y el mismo secreto del webhook, así que el webhook del repositorio sigue funcionando. La clave de despliegue es nueva: el registro la muestra; agrégala al repositorio |
| **Monitorización** | Como en el servidor anterior |
| **Accesos a Redis** | El mismo nombre de usuario, contraseña y base de datos, así que la configuración del sitio web sigue funcionando. Cuando eso no es posible aquí, un acceso nuevo con una contraseña nueva, y un aviso en el registro. Redis debe estar instalado |
| **Tareas cron** | Como el usuario del sitio web, o como root. Se omiten las tareas que ya existen aquí con la misma programación y el mismo comando |
| **Programas en segundo plano** | Se inician como el usuario del sitio web, con el mismo comando, carpeta y entorno |
| **Firewall** | Agrega a ufw las reglas que el panel puede agregar (permitir o denegar un puerto, desde cualquier lugar o desde una dirección). **Activar el firewall** mantiene abiertos SSH, el puerto del panel y los puertos de los sitios web. Las reglas del puerto del panel anterior no están en la copia: este servidor abre el suyo. Si este servidor no tiene ufw (Debian no lo trae), primero va **Instalar ufw**: queda apagado hasta que se active el firewall. Las redirecciones de puertos se comprueban en este servidor como lo hace la página **Firewall y SSH**, antes de agregarlas: la que rechaza falla, con el motivo en el registro. |
| **Seguridad** | Instala fail2ban y luego las jails de los sitios web, con las direcciones que nunca bloquean. El bloqueo por país lo comprueba primero la protección contra bloqueos de este servidor, con tu dirección y las sesiones abiertas, y se rechaza si te dejaría fuera. La programación del análisis de todos los sitios web |
| **Alertas** | Los canales de alerta, con sus direcciones y sus tokens, las alertas activadas y el informe diario |
| **Almacenamiento remoto** | Los almacenamientos, que se guardan solo después de que pase su prueba de conexión. Un servidor SFTP debe presentar la clave de host en la que confiaba el servidor anterior |
| **DNS** | Las cuentas de proveedores de DNS, con sus credenciales. Cada una se comprueba con su proveedor antes de guardarse, como cuando la agregas en **Configuración** → **Proveedores de DNS**. Una cuenta con las mismas credenciales aquí aparece como **Ya está aquí** |
| **Correo** | El relé de correo |
| **Otros ajustes** | Cuánto tiempo se guardan el historial de monitorización y las bases de datos eliminadas, cuando el servidor anterior no usaba el valor predeterminado. Un servidor que eligió su propio valor lo conserva salvo que marques el elemento |
| **Docker** | Las redes de Docker creadas en la pestaña **Redes**, con su subred, su puerta de enlace y su ajuste **Interna**, y los registros privados con sus credenciales. Docker debe estar instalado, por este traslado o de antes. Una red creada con ajustes que el panel no pone queda **A mano**, y una cuya subred se solapa con una red de aquí queda **Rechazado**. Los contenedores, los proyectos de Compose, las imágenes y los volúmenes no se trasladan: consulta [Docker](./docker#moving-to-a-new-server) |
| **Copias automáticas** | Las programaciones, con sus horas, el número de copias que se conservan, los archivos que no se copian y los destinos omitidos |

### Lo que el traslado nunca hace {#what-the-move-never-does}

- Una regla del firewall que deniega SSH, el puerto del panel o un rango de puertos aparece como **Rechazado**: un traslado nunca te deja fuera. Las reglas con una forma que el panel no agrega (perfiles de aplicación, límites, reglas de salida) aparecen como **A mano**.
- Una tarea cron de un usuario de Linux que no es root ni el usuario de un sitio web aparece como **Rechazado**.
- No sobrescribe lo que este servidor ya tiene: se omite un sitio web, una tarea cron, un programa, una regla o una programación que ya existe aquí, y los ajustes de un sitio web que ya existe aquí solo se aplican si los marcas.
- Solo aplica lo que mostró el diálogo. Cada elemento lleva una suma de verificación de lo que hace; el traslado vuelve a leer la copia de seguridad y omite un elemento cuyo contenido cambió desde que el diálogo lo mostró, con "the backup says something else now" en el registro.

### Una copia de los ajustes del panel encontrada en un almacenamiento {#found-panel-backup}

Cualquiera que pueda escribir en el almacenamiento podría poner ahí una copia de los ajustes del panel, o cambiar una. Una copia que encontró **Buscar copias de seguridad** no tiene suma de verificación registrada, así que el panel no puede saber quién la hizo (consulta [Copias de seguridad encontradas en un almacenamiento](#found-backups)). Por eso el diálogo avisa de ello, y cada elemento señalado con **Revísalo** empieza sin marcar y muestra exactamente lo que configuraría:

- las tareas cron de root, con su programación y su comando;
- las tareas cron y los programas en segundo plano de un sitio web que ya existe aquí;
- los programas en segundo plano, con su comando, su carpeta y su entorno;
- los scripts de despliegue con Git;
- cada regla del firewall, y la activación del firewall;
- los canales de alerta, los almacenamientos remotos y el relé de correo, que deciden adónde van las alertas, las copias de seguridad y el correo del servidor;
- las directivas propias del servidor web de un sitio y un proxy inverso hacia una dirección de este servidor, tomados de la copia de seguridad del sitio web, como **Directivas propias del servidor web de (sitio)** y **Proxy inverso de (sitio) hacia este servidor**. Sin la marca, el sitio web se restaura sin sus directivas, y un sitio web cuyo proxy no se aprueba no se crea.

Marca solo lo que reconozcas. Los sitios web en sí se restauran con las reglas de [Copias de seguridad encontradas en un almacenamiento](#found-backups): sus archivos nunca traen enlaces simbólicos, y sus bases de datos deben ser las suyas.

## Copias de seguridad encontradas en un almacenamiento {#found-backups}

Cualquiera que pueda escribir en el almacenamiento puede poner un archivo ahí, o reemplazar uno: los demás usuarios de la cuenta del almacenamiento, el proveedor o alguien que consiguió sus claves. Por eso el panel restaura una copia de seguridad que encontró en un almacenamiento (y que agregaste a la lista) con menos permisos que las copias que hizo él mismo, que tienen una suma de verificación registrada desde que se hicieron:

- **Bases de datos.** Solo se restauran las bases de datos que lista el manifiesto de la copia. Una copia de seguridad de un sitio web restaura solo las bases de datos propias del sitio y las que aún no existen en este servidor: un volcado de una base de datos que pertenece a otro sitio web, o a ningún sitio web, detiene la restauración antes de cambiar nada, con el nombre de la base de datos y su propietario en el registro. Si la copia de la copia de seguridad debe reemplazarla, elimina antes esa base de datos en la página **Bases de datos**. Una copia de seguridad de una base de datos restaura solo su propia base de datos.
- **Las directivas propias del servidor web del sitio** (directivas personalizadas de Nginx, Apache u OpenLiteSpeed, de los ajustes del servidor web del sitio) se agregan tal cual a la configuración del servidor web: pueden ejecutar un programa como root (un `CustomLog` de Apache hacia un programa) o leer los archivos de otro sitio web (un `alias` de Nginx). El diálogo de restauración las muestra, y solo se usan si marcas **Usar estas directivas**. Si no, el sitio web se crea sin ellas, y el registro las muestra para que agregues las que necesites.
- **Los sitios web de proxy inverso** que reenvían a una dirección de enlace local o a una dirección de metadatos de la nube no se crean: crea ese sitio web a mano y luego restaura. Uno que reenvía a este mismo servidor (`localhost` o una de sus direcciones), como un proxy delante de una app que se ejecuta aquí, solo se crea si marcas **Volver a crear este proxy a una dirección de este servidor** en el diálogo de restauración, lo que aprueba esa misma dirección. Sin la marca, la restauración se detiene antes de cambiar nada y dice por qué.
- **Carpetas.** Los archivos de root pasan a ser del propietario de la carpeta, se quitan los bits setuid y setgid, y se omiten los enlaces simbólicos que apuntan fuera de la carpeta; el registro los lista.
- **Aplicaciones.** Solo vuelven los datos de la aplicación, como en toda copia de seguridad de aplicación: consulta [Copias de seguridad de aplicaciones](./backups#app-backups).
- **Cifrado.** Un archivo cuyo nombre termina en `.enc` debe estar cifrado: un archivo comprimido sin cifrar con ese nombre se rechaza, porque el panel nunca sube uno así. En un almacenamiento que cifra, una copia de seguridad sin cifrar se marca como **Sin cifrar** en **Buscar copias de seguridad**: se subió antes de activar el cifrado, o la subió otra persona. Agregarla pide que lo confirmes.

Para una copia de seguridad encontrada en un almacenamiento, el diálogo de restauración muestra lo que configura su manifiesto antes de que confirmes: sus bases de datos y, para un sitio web que no existe aquí, sus alias, la dirección del proxy inverso, el comando de inicio, el entorno de ejecución, el puerto y las reglas de reescritura. Si la copia está cifrada con otra frase de contraseña que la del almacenamiento, escríbela y selecciona primero **Leer la copia**.

## Restaurar un sitio web que no existe aquí {#restoring-a-website-that-doesn-t-exist-here}

Cuando el sitio web de una copia de seguridad no existe en este servidor, el cuadro de diálogo de restauración lo indica, y la restauración lo crea:

- con el mismo dominio y los mismos alias. Si otro sitio web ya tiene un alias, el sitio web se crea sin sus alias;
- con la misma versión de PHP, o la más reciente instalada aquí, con un aviso en el registro;
- marcado como WordPress (o como la otra aplicación) con sus reglas de reescritura y sus propias directivas del servidor web, cuando la copia de seguridad las tiene. Para una copia de seguridad encontrada en un almacenamiento, las directivas solo se usan si las apruebas en el diálogo de restauración (consulta [Copias de seguridad encontradas en un almacenamiento](#found-backups));
- con sus archivos, que pertenecen al usuario del sitio web nuevo;
- con sus bases de datos y sus usuarios. Las copias de seguridad hechas con v0.24.0 y posteriores guardan la contraseña de cada usuario de base de datos, así que la configuración propia del sitio web (`wp-config.php` y similares) sigue funcionando. Con una copia de seguridad más antigua, el usuario recibe una contraseña nueva: WordPress la recibe automáticamente en `wp-config.php`; para otro software, cópiala desde **Bases de datos**.

Lo que no está en la copia de seguridad de un sitio web y por eso no se vuelve a crear: el certificado SSL (obtén uno nuevo en la pestaña **SSL / HTTPS** del sitio web cuando su DNS apunte al servidor nuevo), las tareas cron, las cuentas SFTP, los programas en segundo plano, la redirección de todo el sitio web y los demás ajustes del sitio web (las copias hechas por Nefo 0.28 o posterior traen de vuelta sus carpetas protegidas con contraseña y sus reglas de redirección). Una copia de seguridad de los **Ajustes del panel** sí los tiene: consulta [Trasladar un servidor entero](#move-a-whole-server).

Las copias de seguridad hechas con Nefo 0.24.1 o posterior registran el tipo de cada sitio web: un sitio web de aplicación (Node.js, Python, Java) se vuelve a crear con su entorno de ejecución, su comando de inicio, su puerto y su límite de memoria, y un sitio web de proxy inverso, con su dirección y sus opciones. Primero instala el entorno de ejecución de la aplicación en la página **Software**; si falta, la restauración se detiene y lo indica. Las copias hechas con versiones anteriores solo registran la versión de PHP, y un sitio web así se vuelve a crear como sitio web estático: créalo primero con el mismo dominio y el mismo tipo (consulta [Sitios web](./websites#create-a-website)) y luego restaura; la restauración solo reemplaza entonces sus archivos y sus bases de datos.

Una restauración nunca reemplaza un sitio web sin la confirmación: escribes su dominio en el cuadro de diálogo, exista o no. Restaurar sobre un sitio web que existe reemplaza sus archivos y sus bases de datos, como siempre.

::: tip
Una copia de seguridad de un sitio web contiene las contraseñas de los usuarios de sus bases de datos, junto a los archivos y los volcados. Trata las copias de seguridad con el mismo cuidado que el propio sitio web. Cifrar las copias remotas hace que no se puedan leer en el almacenamiento.
:::

## Otros tipos de copias de seguridad {#other-kinds-of-backups}

| Tipo | En un servidor nuevo |
|---|---|
| **Base de datos** | Se vuelve a crear si falta, con la contraseña de su usuario guardada en la copia de seguridad cuando la copia la tiene |
| **Carpeta** | Se vuelve a crear si falta |
| **Aplicación** | Instala primero la aplicación desde la Tienda de aplicaciones (sus imágenes se vuelven a descargar) y luego restaura |
| **Ajustes del panel** | Muestra lo que configuraría aquí y aplica lo que marques: consulta [Trasladar un servidor entero](#move-a-whole-server) |

## Descifrar una copia a mano {#decrypt-a-copy-by-hand}

También puedes descargar tú mismo un archivo de copia de seguridad del almacenamiento: desde la consola de S3, con un cliente SFTP o desde Google Drive en un navegador. Una copia cifrada (`.tar.gz.enc`) solo necesita su frase de contraseña. Descífrala con el programa `nefo`, en cualquier servidor Linux en el que esté instalado:

```sh
nefo decrypt-backup example.com_20261126-030000.tar.gz.enc
```

Te pide la frase de contraseña y escribe `example.com_20261126-030000.tar.gz` a su lado. Consulta [Línea de comandos](./cli#nefo-decrypt-backup).

El archivo comprimido tiene los archivos del sitio web en `files/` y los volcados de las bases de datos en `databases/`. Descomprímelo con `tar xzf`.

## Formato de las copias cifradas {#format-of-encrypted-copies}

Como referencia, y para descifrar una copia sin Nefo. Todos los números son big-endian.

| Desplazamiento | Tamaño | Contenido |
|---|---|---|
| 0 | 7 | `NEFOENC` (ASCII) |
| 7 | 1 | Versión del formato: 1 |
| 8 | 1 | Derivación de la clave: 1 = scrypt |
| 9 | 1 | Coste de scrypt, log2(N): 16 |
| 10 | 1 | r de scrypt: 8 |
| 11 | 1 | p de scrypt: 1 |
| 12 | 1 | Cifrado: 1 = AES-256-GCM |
| 13 | 1 | log2(tamaño del fragmento): 16, para 64 KiB |
| 14 | 2 | Cero |
| 16 | 32 | Sal, aleatoria para cada archivo |
| 48 | 12 | Comprobación de la clave |
| 60 | 4 | CRC-32 (IEEE) de los bytes 0 a 59 |

- scrypt(frase de contraseña, sal, N, r, p) da 44 bytes. Los bytes 0–31 son la clave AES-256; los bytes 32–43 deben ser iguales a la comprobación de la clave o, si no, la frase de contraseña es incorrecta.
- Después de la cabecera de 64 bytes vienen los fragmentos. El archivo comprimido se corta en trozos del tamaño del fragmento. El último trozo es más corto, posiblemente vacío, así que siempre hay tamaño ÷ fragmento + 1 trozos (redondeado hacia abajo, más uno).
- Cada trozo se sella con AES-256-GCM, con la cabecera de 64 bytes como datos adicionales, y el nonce: el número del trozo desde 0 (8 bytes), 3 bytes a cero y luego `01` para el último trozo y `00` para los demás. Se guarda como el texto cifrado seguido de la etiqueta de 16 bytes.
- El tamaño del archivo es 64 + tamaño + 16 × (tamaño ÷ 65536 + 1).
