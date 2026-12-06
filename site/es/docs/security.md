---
title: Seguridad
description: Cómo protege Nefo su propio inicio de sesión, y cómo usar la revisión de seguridad, el firewall, fail2ban y sus jails de los sitios web, los ajustes de SSH, el bloqueo por país en todo el servidor, la redirección de puertos, el firewall de aplicaciones web, el bloqueo de archivos y el escáner de malware.
---

# Seguridad

Nefo se ejecuta como root, así que primero protege su propio inicio de sesión: una dirección secreta en un puerto aleatorio, HTTPS desde el primer arranque, autenticación de dos factores, límites de inicio de sesión y un registro de actividad. También administra el firewall del servidor (ufw), fail2ban, los ajustes de SSH, el bloqueo por país en todo el servidor y la redirección de puertos con protecciones para que no te quedes fuera, y protege los sitios web con jails de fail2ban, un firewall de aplicaciones web, límites de solicitudes, direcciones bloqueadas y un escáner de malware que puede ejecutarse de forma programada.

Esta página trata de:

- la protección propia del panel: la dirección oculta, HTTPS, los límites de inicio de sesión, la autenticación de dos factores, las sesiones y el registro de actividad;
- la [revisión de seguridad](./security-check), que enumera los ajustes que dejan el servidor expuesto y dónde corregir cada uno;
- el firewall del servidor (ufw), fail2ban con sus jails de los sitios web, los ajustes de SSH, el bloqueo por país en todo el servidor y la redirección de puertos, en la página **Firewall y SSH**;
- la seguridad de los sitios web: el firewall de aplicaciones web, los límites de solicitudes, las direcciones bloqueadas, el bloqueo por país, el bloqueo de archivos y el escáner de malware, a mano o de forma programada.

Para informar de una vulnerabilidad, consulta la [política de seguridad](../security-policy).

## Revisión de seguridad {#security-check}

**Revisión de seguridad**, en el grupo **Seguridad** del menú de la izquierda, ejecuta 28 comprobaciones rápidas del servidor, como el inicio de sesión SSH con contraseña, el firewall, las actualizaciones de seguridad pendientes, las bases de datos abiertas a internet, los puertos de Docker, los archivos que un sitio web sirve por error y los certificados. Cada hallazgo enlaza con la página que lo corrige. Se ejecuta cuando la inicias y una vez al día. Consulta [Revisión de seguridad](./security-check).

## La protección propia del panel {#the-panel-s-own-protection}

### Ruta de entrada oculta {#hidden-entrance-path}

El instalador elige un puerto aleatorio entre 20000 y 49999 y una ruta secreta de 12 letras minúsculas y dígitos. El panel solo responde bajo esa ruta, por ejemplo `https://203.0.113.10:28443/k3x9p2qa7m1z/`. Cualquier otra URL en ese puerto devuelve `404`, así que un escáner no puede saber que allí funciona un panel.

Si pierdes la dirección, ejecuta esto en el servidor:

```sh
nefo info
```

Muestra la URL con la primera dirección IP del servidor, y también con el dominio del panel cuando tiene uno (consulta más abajo). Si el servidor está detrás de una dirección pública aparte, ejecuta `nefo info --host 203.0.113.10` para mostrar la URL con ella.

El puerto y la ruta se guardan como `listen` y `entrance` en `/etc/nefo/config.json`. El panel no tiene ningún ajuste para cambiarlos. Para cambiar la ruta a mano, define `entrance` con 8 a 32 letras minúsculas y dígitos, y luego ejecuta `systemctl restart nefo`.

### Los puertos del panel siguen ocupados {#socket-activation}

systemd mantiene el puerto del panel y el [puerto de las herramientas de bases de datos](./databases#tools-port) con dos unidades de socket, `nefo.socket` y `nefo-tools.socket`, y se los entrega al panel cada vez que arranca. Mientras el panel se reinicia (una actualización, **Reiniciar el panel**, `systemctl restart nefo`), los puertos siguen ocupados, así que ningún otro programa del servidor, como el código de un sitio web, puede escuchar en ellos y mostrar una página de inicio de sesión propia.

El panel escribe las dos unidades a partir de `/etc/nefo/config.json` en cada arranque. Un panel actualizado desde 0.25.0 o anterior las escribe en su primer arranque y pasa a ellas unos segundos después por sí solo, sin liberar su puerto. Para detener el panel, detén las tres unidades: `systemctl stop nefo.socket nefo-tools.socket nefo`. Con solo `systemctl stop nefo`, la siguiente conexión al puerto vuelve a iniciar el panel. Para desactivar las unidades del todo, ejecuta `systemctl disable --now nefo.socket nefo-tools.socket`: el panel escucha entonces en sus puertos por sí mismo, como antes, y quedan libres un momento cada vez que se reinicia. Para volver a activarlas, ejecuta `systemctl enable nefo.socket nefo-tools.socket` y luego `nefo sockets switch`, que pasa el panel a ellas sin liberar sus puertos.

### HTTPS desde el primer arranque {#https-from-the-first-start}

El panel sirve HTTPS desde su primer arranque, con TLS 1.2 o más reciente. Crea un certificado autofirmado en `/var/lib/nefo/tls/`, así que tu navegador te avisa la primera vez. Para quitar el aviso, obtén un certificado gratuito de Let's Encrypt para un dominio que apunte a este servidor:

1. Instala el servidor web desde **Sitios web** si todavía no lo hiciste. Let's Encrypt comprueba el dominio en el puerto 80, y el servidor web le responde.
2. Apunta el registro A del dominio al servidor, sin un proxy ni una CDN.
3. Ve a **Configuración** → **Certificado**.
4. Escribe el **Dominio del panel**, por ejemplo `panel.example.com`, y selecciona **Obtener certificado**.
5. Abre el panel en `https://panel.example.com:28443/k3x9p2qa7m1z/`, con tu propio puerto y tu propia ruta.

El certificado se renueva solo, como los certificados de los sitios web; una renovación fallida se vuelve a intentar cada 12 horas. Para quitarlo, selecciona **Eliminar**: el panel vuelve a su certificado autofirmado. Consulta [Certificados SSL](./ssl) para los certificados en general.

### Límites de inicio de sesión {#sign-in-limits}

- 5 intentos fallidos en 15 minutos bloquean la dirección durante 15 minutos. La página de inicio de sesión dice entonces "Demasiados intentos fallidos. Inténtalo de nuevo en … segundos."
- Cuentan tanto una contraseña incorrecta como un código de dos factores incorrecto. También cuenta una contraseña actual incorrecta en los formularios de contraseña y de 2FA de la página **Cuenta**. Y también en el formulario **Clave nueva** de las claves de API.
- Los intentos enviados a la vez cuentan antes de recibir respuesta: cuando los fallos de una dirección y sus comprobaciones aún en curso suman 5, sus siguientes intentos reciben "Hay demasiados intentos de inicio de sesión a la vez. Espera unos segundos y vuelve a intentarlo." Así, un script que envía muchas contraseñas a la vez sigue teniendo solo 5 intentos.
- El panel comprueba como máximo dos contraseñas a la vez (una en un servidor con menos de cuatro CPU), las envíe quien las envíe, así que una avalancha de inicios de sesión no puede acaparar el procesador. Un intento que ha esperado su turno 2 segundos recibe el mismo mensaje.
- Las direcciones IPv6 se cuentan por red /64, porque un usuario suele controlar una /64 completa.
- Un inicio de sesión correcto pone el contador a cero.
- Un nombre de usuario incorrecto y una contraseña incorrecta dan el mismo mensaje y tardan lo mismo, así que la página de inicio de sesión no revela qué nombres de usuario existen.
- El panel cuenta la dirección que se conecta a él e ignora `X-Forwarded-For`. Si pones un proxy delante del panel, todos los visitantes comparten un mismo contador.

Las contraseñas se guardan como hashes bcrypt, nunca en texto simple.

::: tip
Si te quedas bloqueado, espera 15 minutos. El contador se guarda en memoria, así que reiniciar el panel en el servidor (`systemctl restart nefo`) también lo pone a cero.
:::

### Sesiones y cierre de sesión {#sessions-and-signing-out}

- Un inicio de sesión dura 12 horas. Después vuelves a iniciar sesión, aunque hayas estado activo.
- Para cerrar sesión, abre el menú de la cuenta arriba a la derecha y selecciona **Cerrar sesión**.
- Cambiar tu contraseña cierra tu sesión en todos los dispositivos. Lo mismo hace `nefo reset-password` en el servidor. Ambos revocan también tus claves de API, salvo que las conserves (consulta [Cambiar la contraseña del panel](#change-the-panel-password)).
- Cuando una sesión termina al cerrarla o al cambiar la contraseña, también se cierran las terminales web y de contenedores abiertas con ella: al instante, o en menos de 30 segundos tras `nefo reset-password`.
- Los scripts no pueden leer la cookie de sesión, que solo se envía por HTTPS y solo a la ruta propia del panel.

### Encabezados de seguridad {#security-headers}

Cada página se envía con una Content Security Policy estricta que solo permite scripts del propio panel. El panel también envía `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer` (que mantiene la ruta secreta fuera de los registros de otros sitios web) y una `Permissions-Policy` que desactiva la cámara, el micrófono y la ubicación. Cada cambio necesita un encabezado de solicitud que otros sitios web no pueden enviar, lo que bloquea la falsificación de solicitudes entre sitios.

## Autenticación de dos factores {#two-factor-authentication}

La autenticación de dos factores (2FA) pide un código de 6 dígitos de una aplicación de autenticación en cada inicio de sesión, así que una contraseña robada no basta. Funciona cualquier aplicación que admita los códigos estándar basados en el tiempo, como Google Authenticator, Authy o 2FAS. Mientras la 2FA está desactivada, el panel muestra "La autenticación de dos factores está desactivada" como un problema grave.

### Activar la 2FA {#turn-on-2fa}

1. Ve a **Cuenta** en el menú de la izquierda. También puedes abrir el menú de la cuenta y seleccionar **Contraseña y 2FA**.
2. En **Autenticación de dos factores**, selecciona **Configurar**.
3. Escanea el código QR con tu aplicación, o escribe en ella la **Clave de configuración**. La aplicación muestra la cuenta como Nefo.
4. Escribe el código de 6 dígitos que muestra la aplicación y selecciona **Activar**.

A partir de ahora, la página de inicio de sesión pide un **Código de dos factores** después de tu contraseña.

Los códigos cambian cada 30 segundos. El panel también acepta el código anterior y el siguiente, por si los relojes difieren un poco. Cada código funciona una sola vez: si se rechaza un código, espera al siguiente.

### Desactivar la 2FA {#turn-off-2fa}

En **Cuenta**, en **Autenticación de dos factores**, escribe tu **Contraseña** y un **Código** actual, y luego selecciona **Desactivar**.

### Si pierdes tu teléfono {#if-you-lose-your-phone}

Nefo no tiene códigos de respaldo. La recuperación se hace a través del servidor: inicia sesión por SSH como root y ejecuta:

```sh
nefo reset-password --disable-2fa
```

Esto define una contraseña aleatoria nueva para la cuenta `admin`, desactiva la 2FA, cierra todas las sesiones y muestra la contraseña nueva. Inicia sesión con ella, cambia la contraseña y vuelve a configurar la 2FA. Consulta [Línea de comandos](./cli).

::: warning
Sin tu teléfono, el acceso root al servidor es la única forma de volver a entrar en el panel. Guarda a salvo tu clave SSH o tu contraseña de root, o el acceso a la consola web de tu proveedor.
:::

## Cambiar la contraseña del panel {#change-the-panel-password}

1. Ve a **Cuenta** → **Cambiar contraseña**.
2. Escribe tu **Contraseña actual** y luego la **Contraseña nueva** dos veces (**Repite la contraseña nueva**). Debe tener de 12 a 72 caracteres.
3. Deja activado **Revocar también mis claves de API**, salvo que estés seguro de que nadie más conocía la contraseña anterior. Quien la conocía pudo crear claves de API propias. Los scripts que usan tus claves dejan de funcionar hasta que les des claves nuevas (consulta [Claves de API](./api)).
4. Selecciona **Cambiar contraseña**.

Tu sesión se cierra en todos los dispositivos, y las terminales abiertas en esas sesiones se cierran. Vuelve a iniciar sesión con la contraseña nueva: la página de inicio de sesión indica cuántas claves de API se revocaron.

## Registro de actividad {#activity-log}

**Cuenta** → **Actividad reciente** muestra las 100 entradas más recientes, con la hora, la acción, el usuario, la dirección IP y el detalle. Muestra **Todos** los registros o solo los **Fallos**, y escribe en el cuadro de filtro para buscar. La parte superior de la página muestra tu último inicio de sesión y cuántos inicios de sesión fallidos contiene el registro.

El registro anota:

- los inicios de sesión, los cierres de sesión y los inicios de sesión fallidos, con el motivo (nombre de usuario o contraseña incorrectos, o código 2FA incorrecto);
- los cambios de contraseña, los restablecimientos de contraseña desde la línea de comandos, y la activación o desactivación de la 2FA;
- los cambios hechos en el panel: sitios web, certificados, bases de datos, archivos, copias de seguridad, tareas cron, servicios, reglas de firewall, ajustes y claves de SSH, software y Docker;
- la apertura y el cierre de la terminal, con cuánto tiempo estuvo abierta;
- los reinicios del panel y del servidor.

Las renovaciones automáticas de certificados se anotan con el usuario `system`. Las entradas se conservan 90 días. Cada entrada también se escribe en el registro del servicio del panel, que puedes leer con `journalctl -u nefo`. fail2ban lee de ahí los inicios de sesión fallidos.

## Firewall (ufw) {#firewall-ufw}

Nefo administra el firewall del servidor con ufw. Ve a **Firewall y SSH** → **Firewall (ufw)**.

Si la página dice que ufw no está instalado, instálalo en el servidor. El panel no lo instala:

```sh
apt install ufw
```

### Activar el firewall {#turn-on-the-firewall}

1. Selecciona **Activar el firewall** y confirma.
2. El panel primero permite el puerto SSH (comentario `SSH`) y el puerto del panel (comentario `Nefo`). Cuando hay un servidor web instalado, también permite los puertos 80 y 443 para los sitios web (comentario `Websites`), y 443/UDP cuando OpenLiteSpeed responde por HTTP/3. El [puerto de las herramientas de bases de datos](./databases#tools-port) recibe las reglas del puerto del panel (comentario `Nefo DB tools`). Luego activa ufw. Agrega estas reglas aunque hayas agregado una regla para uno de estos puertos mientras el firewall estaba desactivado, por ejemplo una limitada a tu dirección, así que activar el firewall nunca te deja fuera. Para conservar solo tu regla, elimina después la que vale para todos (consulta el final de [Lo que rechaza el firewall](#what-the-firewall-refuses)).

Puedes [agregar reglas](#add-a-rule) antes de activar el firewall, por ejemplo para un puerto que necesita otro programa del servidor. Mientras el firewall está desactivado, la página las muestra debajo de **Activar el firewall** como comandos de ufw, como `ufw allow 8080/tcp`, en la columna **Regla (comando ufw)**, con cada par IPv4 e IPv6 mostrado una sola vez. Entran en vigor cuando activas el firewall. ufw solo numera sus reglas mientras está activado, así que para eliminar una de ellas, primero activa el firewall.

Todos los demás puertos de entrada quedan cerrados salvo que una regla los permita. Si instalas el servidor web más adelante, con el firewall activado, Nefo abre en ese momento los puertos 80 y 443.

Si tu proveedor tiene un firewall en la nube (grupo de seguridad), abre allí también los mismos puertos. Nefo no puede modificarlo.

### Agregar una regla {#add-a-rule}

1. Selecciona **Agregar regla**.
2. Elige **Permitir** o **Denegar**.
3. En **Puerto, p. ej. 8080**, escribe un puerto, o un rango como `6000:6010`.
4. Elige el **Protocolo**: TCP, UDP, o TCP + UDP. Un rango necesita un solo protocolo: con TCP + UDP se convierte en TCP.
5. En **Desde**, escribe una dirección IP o una red como `198.51.100.0/24`. Déjalo vacío para permitir o denegar a todos.
6. Si quieres, agrega un **Comentario** de hasta 60 caracteres, sin comillas.
7. Selecciona **Agregar**.

La página muestra tu propia dirección IP encima de la lista, lo que ayuda cuando permites un puerto solo para ti.

ufw revisa las reglas de arriba abajo y usa la primera que coincide. Una regla **Denegar** con una dirección en **Desde** se pone al principio de la lista, para que surta efecto incluso en un puerto que una regla posterior permite para todos. Las demás reglas se agregan al final.

::: tip
Para mantener una dirección alejada de un solo sitio web, usa en su lugar los ajustes de **Bloquear acceso** del sitio web (consulta más abajo).
:::

La lista también muestra las reglas que agregaste con ufw en la línea de comandos. **Limitar** permite un puerto pero rechaza, durante un tiempo, una dirección que abre 6 conexiones en 30 segundos (`ufw limit`). **Rechazar** rechaza como **Denegar**, pero se lo comunica de inmediato al otro lado.

### Eliminar una regla {#delete-a-rule}

Selecciona el icono de la papelera al final de la fila de la regla y confirma. Si las reglas cambiaron desde que abriste la página, el panel se niega y te pide que recargues, así que nunca elimina la regla equivocada.

### Lo que rechaza el firewall {#what-the-firewall-refuses}

Estas protecciones evitan que te quedes fuera:

- Una regla que permite el puerto SSH o el puerto del panel muestra **protegida** cuando es tu última vía de entrada desde la dirección que usas ahora (que aparece encima de la lista). No se puede eliminar aquí. Cuando otra regla también deja entrar a tu dirección, la regla se puede eliminar.
- Se rechaza una regla **Denegar** para el puerto SSH o el puerto del panel con **Desde** vacío. Se permite una regla **Denegar** para una dirección o una red concreta.
- Las reglas del puerto de las herramientas de bases de datos marcadas `Nefo DB tools` siguen a las del puerto del panel: cuando agregas o eliminas una regla para el puerto del panel, el panel hace lo mismo para el puerto de las herramientas de bases de datos. Muestran **phpMyAdmin · Adminer** y **protegida**, y no se pueden eliminar por separado.

Para que solo tu propia dirección llegue al panel: agrega una regla **Permitir** para el puerto del panel con tu dirección en **Desde**, y luego elimina la regla que permite el puerto desde cualquier lugar (y su copia IPv6). Si tu dirección cambia más adelante, usa la consola web de tu proveedor para ejecutar `ufw allow <port>/tcp`.

Las reglas para el acceso remoto a bases de datos (el puerto 3306 para MariaDB y MySQL; el puerto del clúster, 5432 de forma predeterminada, para PostgreSQL) se agregan y se quitan desde la página **Bases de datos**. Cámbialas allí. Consulta [Bases de datos](./databases#allow-remote-access) y [PostgreSQL](./postgresql#postgresql-remote-access).

## Protección contra fuerza bruta (fail2ban) {#brute-force-protection-fail2ban}

fail2ban bloquea las direcciones que fallan una y otra vez al iniciar sesión, en SSH y en el panel. Sus [jails de los sitios web](#website-jails) también pueden bloquear las direcciones que atacan tus sitios web.

### Instalar fail2ban {#install-fail2ban}

1. Ve a **Firewall y SSH** → **Protección contra fuerza bruta (fail2ban)**.
2. Selecciona **Instalar fail2ban**. La instalación se ejecuta en segundo plano con un registro en vivo.

Nefo configura dos jails en `/etc/fail2ban/jail.d/panel.conf`:

| Jail | Vigila | Bloquea tras | Tiempo de bloqueo |
|---|---|---|---|
| `sshd` | Los inicios de sesión SSH, incluido SFTP | 5 fallos en 10 minutos | 1 hora |
| `panel` | Los inicios de sesión en el panel que fallan, o que rechaza el límite de inicio de sesión | 10 en 10 minutos | 1 hora |

Una dirección bloqueada no puede llegar al puerto que protege la jail. El propio límite de inicio de sesión del panel (5 fallos en 15 minutos) actúa primero. Una dirección que sigue intentándolo mientras está bloqueada queda entonces bloqueada en el firewall por la jail `panel`, en el puerto del panel y en el puerto de las herramientas de bases de datos.

El panel reescribe este archivo, y su filtro en `/etc/fail2ban/filter.d/panel.conf`, así que no los edites a mano. Cuando cambias el puerto SSH, la jail `sshd` lo sigue.

En un servidor sin el comando `iptables`, como Debian 12 sin ufw, la forma de bloquear predeterminada de fail2ban fallaría sin avisar. Nefo hace entonces que las jails bloqueen con nftables (`banaction = nftables-multiport` en este archivo), y respeta la elección del sistema donde existe `iptables`. Lo comprueba cada vez que escribe el archivo: cuando el panel se inicia (también tras una actualización), cada hora, y cuando cambias el puerto SSH o las jails de los sitios web.

### Ver y desbloquear direcciones {#see-and-unblock-addresses}

La tabla enumera cada **Servicio protegido**, sus **Fallos recientes** y las direcciones **Bloqueadas ahora**, con el número total de bloqueos. Para desbloquear una dirección, selecciona **Desbloquear** junto a ella.

Si fail2ban está instalado pero detenido, inícialo en la página **Servicios**.

::: tip
Si te bloqueaste el acceso por SSH, inicia sesión en el panel desde tu red actual y selecciona **Desbloquear**. También puedes ejecutar `fail2ban-client set sshd unbanip 203.0.113.10` desde la **Terminal** del panel.
:::

### Jails de los sitios web {#website-jails}

La tarjeta **Jails de los sitios web**, debajo de la tabla, agrega tres jails que leen los registros de acceso de tus sitios web y bloquean las direcciones que los atacan, solo en los puertos 80 y 443, por TCP y UDP (HTTP/3). Una dirección bloqueada sigue pudiendo llegar a SSH y al panel. Cada jail está desactivada hasta que la actives.

| Jail | Qué cuenta | Valor predeterminado |
|---|---|---|
| **Inicio de sesión de WordPress** (`nefo-wordpress`) | Las solicitudes POST a `wp-login.php` y `xmlrpc.php` respondidas con 200. WordPress vuelve a mostrar el formulario (200) tras una contraseña incorrecta y redirige (302) tras una correcta, que no se cuenta. Una sola solicitud a `xmlrpc.php` puede probar cientos de contraseñas. | 10 intentos en 10 minutos, bloqueo de 60 minutos |
| **Escáneres de vulnerabilidades** (`nefo-scan`) | Las solicitudes de archivos que solo busca un atacante, sea cual sea la respuesta: `.env`, `.git/`, `.svn/`, `.hg/`, `.DS_Store`, `.aws/`, `.ssh/`, `.htpasswd`, copias de `wp-config.php`, archivos de copia de seguridad como `backup.zip` o `database.sql`, `eval-stdin.php` y `phpunit/`. También las solicitudes de archivos PHP que no existen (404). Los demás 404, como una imagen que falta, no se cuentan. | 8 en 10 minutos, 60 minutos |
| **Protección con contraseña** (`nefo-auth`) | Los nombres de usuario o las contraseñas incorrectos en un sitio web con [protección con contraseña](./websites#suspend-redirect-or-password-protect-a-website), o en una carpeta que protege un archivo `.htaccess` (HTTP 401 con un nombre de usuario). La primera solicitud del navegador no lleva nombre de usuario y no se cuenta. | 10 en 10 minutos, 60 minutos |

Para activarlos:

1. Ve a **Firewall y SSH** → **Protección contra fuerza bruta (fail2ban)**. fail2ban tiene que estar instalado.
2. En **Jails de los sitios web**, activa las jails que quieras.
3. Para cada uno, define **Intentos**, **En (minutos)** y **Bloquear durante (minutos)**, o selecciona **Valores predeterminados**. Los intentos van de 1 a 1000, el intervalo de tiempo de 1 a 1440 minutos, y el tiempo de bloqueo de 1 a 43200 minutos (30 días).
4. En **Inicio de sesión de WordPress**, **Contar las peticiones a xmlrpc.php** está marcado. Desmárcalo si usas Jetpack o la app móvil de WordPress: inician sesión a través de `xmlrpc.php`. La jail cuenta entonces solo `wp-login.php`.
5. Si quieres, enumera direcciones en **Nunca bloquear** (consulta más abajo).
6. Selecciona **Guardar**.

Las jails leen el registro de acceso de cada sitio web, como `example.com.access.log`, tanto en Nginx como en Apache y OpenLiteSpeed. Cuando agregas o eliminas un sitio web, las jails se adaptan en menos de un minuto. Cuando una jail bloquea una dirección, esta aparece en la tabla de arriba con el nombre de la jail, y **Desbloquear** funciona igual que en las demás jails.

Si fail2ban viene de una versión anterior del panel sin el comando `nft`, el panel instala nftables al guardar, con un registro en vivo, porque fail2ban lo necesita para bloquear en las versiones actuales de Debian y Ubuntu.

Nefo escribe las jails en `/etc/fail2ban/jail.d/nefo-web.conf` y sus filtros en `/etc/fail2ban/filter.d/nefo-wordpress.conf`, `nefo-scan.conf` y `nefo-auth.conf`, y los quita cuando todas las jails están desactivadas. No los edites a mano.

#### Nunca bloquear {#never-block}

**Nunca bloquear** admite hasta 50 direcciones o redes, una por línea, como `203.0.113.7` o `198.51.100.0/24`, ninguna más amplia que una /8 en IPv4 o una /16 en IPv6. Ninguna jail las bloquea, ni siquiera `sshd` y `panel`: el panel las escribe como `ignoreip` de fail2ban en los dos archivos. Las direcciones del propio servidor, loopback y las direcciones de Cloudflare tampoco se bloquean nunca.

La tarjeta muestra tu propia dirección. Cuando no está en la lista, lo indica: selecciona **Agregar mi dirección (…)** para agregarla. Hazlo si pruebas tus sitios web con un escáner, o si compartes tu red con otras personas: una jail nunca bloquea una dirección de la lista, así que tus propias pruebas no pueden dejarte fuera de tus sitios web.

#### Sitios web detrás de Cloudflare {#website-jails-behind-cloudflare}

Cuando los visitantes de un sitio web pasan por el proxy de Cloudflare, las solicitudes llegan al servidor desde direcciones de Cloudflare, que nunca se bloquean, así que el firewall del servidor no puede detener a esos visitantes. La tarjeta enumera estos sitios web: los que tienen activado **Los visitantes llegan a través del proxy de Cloudflare**, y aquellos cuyo registro de acceso termina con solicitudes desde direcciones de Cloudflare. Para ellos, usa las reglas de firewall de Cloudflare.

#### Cuánto cuestan las jails de los sitios web {#website-jails-cost}

No se ejecuta ningún programa adicional: las jails funcionan dentro de fail2ban, que ya está en ejecución. fail2ban revisa cada registro de acceso una vez por segundo y lee solo las líneas nuevas. En una prueba con 61 registros de acceso y sitios web sin tráfico, fail2ban en total usó cerca del 1,2 % de un núcleo de CPU (0,8 % con un registro), y su memoria creció menos de 1 MB. Un sitio web con mucho tráfico hace que fail2ban lea más líneas.

## Ajustes de SSH {#ssh-settings}

Ve a **Firewall y SSH** → **SSH**.

| Ajuste | Opciones |
|---|---|
| **Puerto** | de 1 a 65535 |
| **Inicio de sesión de root** | **Solo con una clave SSH (recomendado)**, **Con una clave o una contraseña**, **No permitido** |
| **Permitir el inicio de sesión con contraseña** | Activado o desactivado, para todas las cuentas |

Selecciona **Guardar**. El panel escribe sus ajustes en `/etc/ssh/sshd_config.d/00-panel.conf`, que tiene prioridad sobre los demás archivos de ajustes de SSH. También desactiva el inicio de sesión keyboard-interactive. Antes de reiniciar SSH, prueba los ajustes nuevos con `sshd -t`. Si la prueba falla, vuelve el archivo anterior y no cambia nada.

::: warning
Mantén abierta tu sesión SSH actual después de guardar. Abre una conexión nueva y comprueba que puedes iniciar sesión antes de cerrar la anterior.
:::

### Lo que rechazan los ajustes de SSH {#what-the-ssh-settings-refuse}

- Ajustes con los que ya nadie podría iniciar sesión por SSH. Por ejemplo: desactivar el inicio de sesión con contraseña mientras ninguna cuenta tiene una clave SSH; el inicio de sesión de root **Solo con una clave SSH** mientras root no tiene clave; o root en **No permitido** mientras ninguna otra cuenta puede iniciar sesión.
- Un puerto que ya está ocupado: el propio puerto del panel, 80, 443, o cualquier puerto en el que escuche otro programa.
- Un puerto nuevo cuando SSH se inicia mediante la activación por socket de systemd. La página muestra entonces **activado por socket** y el campo del puerto queda bloqueado. Cambia el puerto en la línea de comandos.

Para decidir si alguien todavía podría iniciar sesión, el panel revisa root y las cuentas de personas (UID 1000 o más) con una shell de inicio de sesión: sus claves en `~/.ssh/authorized_keys` (o en los archivos definidos por `AuthorizedKeysFile`), sus contraseñas, y `AllowUsers`, `DenyUsers`, `AllowGroups` y `DenyGroups`. No lee los bloques `Match`. La página enumera quién puede iniciar sesión ahora, y cómo (clave o contraseña). Cuando root no tiene clave, también muestra una advertencia con un botón **Agregar clave** (consulta [Claves SSH](#ssh-keys)).

SSH no se puede detener desde la página **Servicios**, solo reiniciar o recargar.

::: warning
Con el inicio de sesión de root en **No permitido**, necesitas otra cuenta que pueda usar `sudo`; si no, podrás iniciar sesión, pero no administrar el servidor por SSH. Nefo no crea esa cuenta, ni comprueba que pueda usar `sudo`.
:::

### Cambiar el puerto SSH {#change-the-ssh-port}

1. Escribe el **Puerto** nuevo, selecciona **Guardar** y confirma.
2. Si el firewall está activado, el panel abre el puerto nuevo (comentario `SSH`) antes de que SSH pase a usarlo. Si fail2ban está instalado, su jail `sshd` también pasa al puerto nuevo.
3. Si tu proveedor tiene un firewall en la nube, abre allí también el puerto nuevo.
4. Prueba una conexión nueva, por ejemplo `ssh -p 2222 root@203.0.113.10`.
5. La regla de firewall del puerto anterior se queda, y ya no está protegida. Elimínala en **Firewall (ufw)** cuando el puerto nuevo funcione.

Las cuentas SFTP de tus sitios web se conectan por el mismo puerto.

### Claves SSH {#ssh-keys}

**Claves SSH**, debajo de los ajustes de SSH, enumera las claves públicas de root y de las cuentas de personas (UID 1000 o más, con una shell de inicio de sesión), agrupadas por cuenta. Nefo las lee de `~/.ssh/authorized_keys`, o de los archivos definidos por `AuthorizedKeysFile`. Cada clave muestra su tipo y tamaño (como `ed25519` o `rsa 4096`), su comentario, su huella SHA256 y sus opciones si las tiene, como `from="…"` o `command="…"`. Una clave DSA, o una clave RSA de menos de 2048 bits, se marca como **débil**: las versiones actuales de OpenSSH las rechazan. Agrega una clave nueva y luego quita la débil.

Las cuentas SFTP de tus sitios web no aparecen: sus claves están en los ajustes de SFTP de cada sitio web.

#### Agregar una clave {#add-a-key}

1. En tu computadora, crea un par de claves si todavía no tienes uno. Esto funciona igual en PowerShell en Windows 10 y posteriores:
   ```sh
   ssh-keygen -t ed25519
   ```
   La clave privada va a `~/.ssh/id_ed25519` y se queda en tu computadora. La clave pública va a `~/.ssh/id_ed25519.pub`.
2. Muestra la clave pública y copia la línea completa, que empieza por `ssh-ed25519`:
   ```sh
   cat ~/.ssh/id_ed25519.pub
   ```
3. En el panel, en **Claves SSH**, selecciona **Agregar clave**.
4. Elige la **Cuenta**, pega la línea en **Clave pública** y selecciona **Agregar clave**.
5. Pruébala desde una terminal nueva, por ejemplo `ssh root@203.0.113.10`.

Nefo agrega la clave al final del `~/.ssh/authorized_keys` de la cuenta. Cuando falta la carpeta o el archivo, los crea, con la cuenta como propietaria y los modos 700 y 600. Rechaza:

- una clave privada, como una que empieza por `-----BEGIN OPENSSH PRIVATE KEY-----`. Si pegaste una clave privada en algún lugar por error, crea un par de claves nuevo;
- más de una línea. En PuTTYgen, copia el cuadro **Public key for pasting into OpenSSH authorized_keys file**;
- las claves DSA, y las claves RSA de menos de 2048 bits;
- una clave que la cuenta ya tiene;
- un archivo `authorized_keys` o una carpeta `.ssh` que sea un enlace simbólico, o que no sea un archivo o una carpeta normal. Una cuenta podría hacer que apunte a otro archivo del servidor, así que Nefo ni lo lee ni lo cambia.

#### Quitar una clave {#remove-a-key}

Selecciona el icono de la papelera junto a la clave y confirma. La confirmación nombra la clave por su tipo, su huella y su comentario. Si con los ajustes actuales nadie podría iniciar sesión por SSH sin esta clave, el panel se niega: agrega antes otra clave, o permite el inicio de sesión con contraseña.

Las claves agregadas y quitadas se anotan en el registro de actividad, con la cuenta y la huella de la clave.

### Desactivar el inicio de sesión con contraseña {#turn-off-password-sign-in}

1. En [Claves SSH](#ssh-keys), agrega tu clave pública para root, o para la cuenta con la que inicias sesión.
2. Abre una terminal nueva e inicia sesión con la clave. Si SSH pide una contraseña, la clave no se está usando: comprueba que la agregaste a la cuenta con la que inicias sesión.
3. Desactiva **Permitir el inicio de sesión con contraseña** y selecciona **Guardar**. Si nadie tiene una clave, el panel se niega (consulta [Lo que rechazan los ajustes de SSH](#what-the-ssh-settings-refuse)).
4. Mantén abierta tu sesión actual, y comprueba una vez más una conexión nueva antes de cerrarla.

Las cuentas SFTP de tus sitios web conservan su propio método de inicio de sesión, contraseña o clave, aunque el inicio de sesión con contraseña esté desactivado para SSH.

Mientras root pueda iniciar sesión con contraseña, el panel muestra "Root puede iniciar sesión por SSH con contraseña" como un problema grave.

## Bloqueo por país en todo el servidor {#server-country-blocking}

El bloqueo por país de la página **Firewall y SSH** rechaza las conexiones nuevas de los países que elijas, en todos los puertos o en los que elijas, para todo el servidor. El firewall del kernel (nftables) las descarta antes de que lleguen a cualquier programa: SSH, el panel, el correo, los puertos publicados de Docker, un servidor de juegos. Para bloquear países en un solo sitio web, usa en su lugar el [bloqueo por país](./website-protection) de ese sitio web.

1. Ve a **Firewall y SSH** → **Bloqueo por país**.
2. Elige **Bloquear los países de abajo** o **Dejar entrar solo a los países de abajo**.
3. Agrega los países: escribe el nombre de un país o su código de dos letras, y haz clic en él. Puedes elegir hasta 100.
4. Elige los **Puertos**: **Todos los puertos**, o cualquiera de **SSH (puerto …)**, **El panel y las herramientas de bases de datos (puertos …)**, **Sitios web (puertos 80 y 443)** y **Otros puertos**, como `8080, 3000-3010, 51820/udp` (TCP salvo que agregues `/udp`).
5. Si quieres, enumera direcciones en **Nunca bloquear**, una por línea, como la red de tu oficina.
6. Selecciona **Comprobar**. La primera vez, el panel descarga la base de datos de países (unos 5 MB) de db-ip.com. El resultado muestra cuántos rangos de direcciones contienen las reglas y cuánta memoria del kernel ocupan, tu dirección y su país, y quién está conectado ahora (consulta más abajo).
7. Selecciona **Guardar** y confirma.

**Todos los puertos** cubre todos los puertos TCP y los puertos UDP por debajo del rango efímero del servidor (normalmente por debajo de 32768): los puertos UDP más altos llevan las respuestas a las solicitudes del propio servidor, como las de DNS. **Sitios web (puertos 80 y 443)** cubre TCP y UDP (HTTP/3). Una [redirección de puertos](#port-forwarding) hacia uno de los puertos que elegiste también queda cubierta en su puerto exterior.

Para desactivarlo, elige **Desactivado** y selecciona **Guardar**.

### Lo que rechaza el bloqueo por país {#what-country-blocking-refuses}

- Se rechazan los ajustes que rechazarían tu propia dirección en SSH, el panel o las herramientas de bases de datos, así que no puedes quedarte fuera. Agrega antes tu dirección en **Nunca bloquear** (**Agregar mi dirección (…)**), o deja fuera esos puertos.
- Antes de guardar, **Comprobar** enumera, en **Conectados ahora**, cada dirección conectada a SSH, al panel o a las herramientas de bases de datos, con su país y si su próxima conexión sería **rechazada** o **permitida**. Las conexiones abiertas siguen abiertas.
- Como máximo 200 000 rangos de direcciones. Bloquear muchos países grandes puede superar ese límite: elige menos, o deja entrar solo a los países que necesitas.

### Lo que nunca se bloquea {#server-country-never-blocked}

- Las conexiones que ya están abiertas: solo se rechazan las nuevas (el primer paquete de una conexión TCP, y el UDP hacia puertos por debajo del rango efímero).
- Las conexiones del propio servidor hacia esos países, como las actualizaciones, los webhooks y las copias de seguridad, y sus respuestas.
- Loopback, las direcciones privadas y otras direcciones reservadas (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`, etc.).
- Las direcciones y redes de **Nunca bloquear**.

Los visitantes que llegan a través de Cloudflare u otro proxy se conectan desde las direcciones del proxy. Para esos sitios web, bloquea países en Cloudflare o con el bloqueo por país del propio sitio web.

### Cómo funciona y cuánto cuesta {#server-country-cost}

Las reglas son una tabla propia de nftables, `inet nefo_country`, con los rangos de direcciones de los países en conjuntos para IPv4 e IPv6, que se revisa antes que Docker y ufw. Ocupan unos 150 bytes de memoria del kernel por rango de direcciones: menos de 1 MB para la mayoría de los países, y unos 15 MB para Estados Unidos, que es el que tiene más rangos. Comprobar una conexión con los conjuntos no usa una cantidad apreciable de CPU, y en reposo no se ejecuta ningún programa.

Nefo guarda las reglas en `/var/lib/nefo/firewall/country-block.nft`. Una pequeña unidad de systemd, `nefo-country-block.service`, las carga en cada arranque antes de que se active la red, y termina. Las recargas de ufw no las tocan. Los datos de países vienen de la misma base de datos de DB-IP que el bloqueo por país de los sitios web, y se actualizan cada mes: el panel vuelve a cargar las reglas cuando llega una edición nueva, y cuando cambias el puerto SSH. La pestaña muestra **Activado** y cuántas conexiones rechazó desde que se cargaron las reglas.

## Redirección de puertos {#port-forwarding}

La redirección de puertos pasa las conexiones que llegan a un puerto de este servidor a otro puerto de este servidor (por ejemplo, del 2222 al 22), o a un puerto de otro host (por ejemplo, del 8443 a 10.0.0.5:443). Necesita ufw.

1. Ve a **Firewall y SSH** → **Redirección de puertos**.
2. Selecciona **Agregar redirección**.
3. Elige el **Protocolo**: TCP o UDP.
4. En **Puerto en este servidor**, escribe el puerto que recibe las conexiones.
5. En **Va a**, elige **Un puerto de este servidor**, u **Otro host** y escribe la **Dirección IPv4 del host**.
6. En **Su puerto**, escribe el puerto de destino.
7. Si quieres, agrega un **Comentario** de hasta 60 caracteres, sin comillas.
8. Selecciona **Agregar**. Si el panel muestra advertencias, léelas y selecciona **Agregar de todos modos** para continuar.

Las redirecciones se aplican mientras el firewall está activado. Si está desactivado, la página lo indica: empiezan a funcionar cuando lo actives.

El puerto de destino sigue cerrado a las conexiones directas: solo entran las conexiones que pasan por la redirección. Las redirecciones a este servidor funcionan con IPv4 e IPv6, y las redirecciones a otro host, con IPv4. Para quitar una redirección, selecciona el icono de la papelera de su fila y confirma.

### Lo que rechaza la redirección de puertos {#what-port-forwarding-refuses}

- Los puertos propios de SSH, del panel y de las herramientas de bases de datos no se pueden redirigir, y los puertos del panel y de las herramientas de bases de datos no pueden ser un destino: solo el firewall decide quién llega a ellos.
- Un puerto que ya usa un programa del servidor, o uno que ya está redirigido.
- Un programa que escucha solo en `127.0.0.1`: una redirección no puede llegar a él. Haz que escuche en todas las direcciones (`0.0.0.0`).
- Otro host indicado por una dirección IPv6, o por una dirección de loopback, de enlace local o de multidifusión.
- Más de 50 redirecciones.

El panel avisa, y te pide que confirmes con **Agregar de todos modos**, cuando:

- el firewall no deja que todos lleguen al puerto de destino, pero a través de la redirección todos pueden;
- el destino es un servicio que rara vez debería estar expuesto a internet, como MySQL/MariaDB (3306), PostgreSQL (5432), Redis (6379), Memcached (11211), MongoDB (27017), Elasticsearch (9200) o PHP-FPM (9000);
- el destino es SSH, lo que abre SSH en un puerto más (fail2ban y el bloqueo por país siguen aplicándose a ese puerto);
- ningún programa escucha ahora en el puerto de destino;
- el destino es otro host: se activa el reenvío IPv4, y el host ve todas las conexiones llegar desde la dirección de este servidor.

### Cómo funciona {#how-port-forwarding-works}

Las reglas viven en ufw. Nefo agrega un bloque marcado a `/etc/ufw/after.init`, que ufw ejecuta cada vez que arranca o se detiene. El bloque ejecuta `/etc/ufw/nefo-forward.init`, que carga las reglas de `/etc/ufw/nefo-forward.rules` y `/etc/ufw/nefo-forward6.rules`. Así, las redirecciones se mantienen tras `ufw reload` y los reinicios, y desaparecen mientras ufw está desactivado. No edites estos archivos a mano.

Para una redirección a otro host, Nefo activa el reenvío IPv4 en `/etc/sysctl.d/60-nefo-forward.conf`. Cuando se quita la última redirección de ese tipo, lo vuelve a desactivar si antes estaba desactivado y Docker, que también lo necesita, no está en ejecución. Cuando se quita la última redirección, `after.init` queda exactamente como estaba.

Los bloqueos de fail2ban y el bloqueo por país siguen aplicándose a las conexiones redirigidas. La redirección de puertos no cuesta nada en reposo: las reglas forman parte del firewall.

## Seguridad de los sitios web {#website-security}

Cada sitio web tiene sus propios ajustes de seguridad. Ve a **Sitios web**, abre el sitio web seleccionando su nombre o **Ajustes**, y usa las pestañas del grupo **Seguridad**.

### Puertos que un sitio web no puede tomar {#bind-filter}

El código de cada sitio web se ejecuta como su propio usuario de Linux, pero cualquier programa puede escuchar en un puerto libre desde 1024. Desde la 0.27.0, el filtro de puertos de Nefo mantiene el código de los sitios web fuera de los puertos de Redis, de las bases de datos y de las aplicaciones de los demás sitios web; sin él, un sitio web hackeado podría quedarse con ellos mientras se reinician. PHP, las tareas cron, las tareas de `at` y los comandos que Nefo ejecuta como el usuario de un sitio web no pueden escuchar en ningún puerto; un sitio web de aplicación puede escuchar en su propio puerto, y un programa en segundo plano en los puertos que se le asignaron. Las conexiones salientes no se ven afectadas, y root nunca se filtra. La [revisión de seguridad](./security-check#bind-filter) avisa cuando el filtro no funciona en el servidor.

### Firewall de aplicaciones web {#web-application-firewall}

El firewall de aplicaciones web (WAF) es ModSecurity con el OWASP Core Rule Set, ambos gratuitos y de código abierto. Revisa cada solicitud y detiene la inyección SQL, el cross-site scripting (XSS), la inclusión de archivos, los escáneres conocidos y otros ataques comunes. Funciona con Nginx, Apache y OpenLiteSpeed.

1. Instálalo una vez: **Software** → **Firewall web (ModSecurity)** → **Instalar**. Los sitios web mantienen el firewall desactivado hasta que lo actives. Cuando la distribución no tiene un módulo de ModSecurity para el servidor web, la tarjeta lo indica y no ofrece la instalación: Ubuntu 22.04 no tiene ninguno para Nginx, aunque allí funcionan Apache y OpenLiteSpeed, y Nginx funciona a partir de Ubuntu 24.04.
2. Ve a **Sitios web** → (sitio) → **Firewall web (WAF)**.
3. Elige un modo:
   - **Desactivado**
   - **Solo detectar: registrar ataques, no bloquear nada**
   - **Bloquear ataques**: el visitante recibe HTTP 403.
4. Selecciona **Guardar**.

Empieza con solo detectar durante unos días, y revisa los eventos en busca de falsas alarmas antes de bloquear. Los sitios web que ejecutan WordPress o usan el preajuste de reescritura de WordPress o de Drupal reciben automáticamente las excepciones del conjunto de reglas para esas aplicaciones.

**Eventos recientes del firewall** enumera las 50 solicitudes más recientes que las reglas marcaron en este sitio web: la hora, la dirección IP, la solicitud, las reglas que coincidieron, y si se marcó como **bloqueada** o solo como **registrada**. Los eventos vienen de `/var/log/panel-waf/audit.log`, que se rota a diario y se conserva 7 días.

Solo se inspeccionan los primeros 13 MB de una solicitud, así que las subidas grandes siguen funcionando. Si quitas el WAF en la página **Software**, cada sitio web conserva su modo, que se vuelve a aplicar cuando lo reinstalas.

### Límite de solicitudes y direcciones bloqueadas {#rate-limit-and-blocked-addresses}

Ve a **Sitios web** → (sitio) → **Bloquear acceso**.

- **Límite de solicitudes (solicitudes por segundo por visitante, 0 = desactivado)**: solo cuenta las solicitudes de PHP y de aplicaciones, no las imágenes, el CSS ni los scripts. Se permiten ráfagas de hasta cinco veces el límite; por encima, los visitantes reciben HTTP 429. 10 es adecuado para la mayoría de los sitios web, y el valor más alto es 1000. Solo Nginx tiene este ajuste: en Apache y OpenLiteSpeed no aparece.
- **Direcciones IP bloqueadas**: una dirección o un rango IPv4 o IPv6 por línea, como `203.0.113.7` o `198.51.100.0/24`, hasta 200 por sitio web. Los visitantes bloqueados reciben HTTP 403.

Selecciona **Guardar**. Ambos funcionan por sí solos, sin el firewall de aplicaciones web, y en todos los tipos de sitio web, incluidos los sitios web de proxy inverso. La misma pestaña tiene **Protección con contraseña**, que se describe en [Sitios web](./websites#suspend-redirect-or-password-protect-a-website).

Detrás del proxy de Cloudflare, todas las solicitudes vienen de direcciones de Cloudflare, así que la dirección de un visitante bloqueado nunca coincide y el límite de solicitudes cuenta a todos los visitantes juntos. Activa **Los visitantes llegan a través del proxy de Cloudflare** en la misma pestaña: consulta [Detrás del proxy de Cloudflare](./websites#behind-cloudflare-s-proxy).

### Análisis de malware {#malware-scan}

El escáner busca web shells, puertas traseras, código oculto y scripts inyectados en los archivos de un sitio web. No cambia nada hasta que pones un archivo en cuarentena.

1. Ve a **Sitios web** → (sitio) → **Análisis de malware**.
2. Selecciona **Analizar ahora**. El análisis se ejecuta en segundo plano con un registro en vivo.

El escáner lee la carpeta del sitio web, como `/var/www/example.com`. Omite las carpetas `.git` y los archivos de más de 5 MB, y no sigue los enlaces simbólicos. Revisa los archivos PHP (también el código PHP en archivos con otros nombres), los archivos JavaScript y HTML, y las imágenes.

| Hallazgo | Gravedad |
|---|---|
| Web shell conocida | crítica |
| Ejecuta código enviado por el visitante | crítica |
| Llama a una función que nombra el visitante | crítica |
| Ejecuta comandos de shell enviados por el visitante | crítica |
| Ejecuta código oculto (codificado) | alta |
| Decodifica datos ocultos enviados por el visitante | alta |
| Construye una función a partir de la entrada del visitante | alta |
| Script de subida que deja al visitante elegir dónde van los archivos | alta |
| Inyección de script ofuscado | alta |
| Código PHP oculto en una imagen | alta |
| Ejecución de código mediante preg_replace /e | revisar |
| Datos codificados largos junto a código que los decodifica | revisar |
| Texto muy ofuscado junto a código que lo ejecuta | revisar |
| Archivo PHP en una carpeta de subidas | revisar |

Cada hallazgo muestra el archivo, la línea y un fragmento breve. No se informa de un archivo PHP en una carpeta de subidas que solo contiene un comentario, como el `index.php` "Silence is golden" de WordPress.

El panel conserva el último análisis de cada sitio web. Para analizar todos los sitios web de forma programada, consulta [Análisis programado de todos los sitios web](#scheduled-malware-scan).

### Cuarentena y restauración {#quarantine-and-restore}

Selecciona **Poner en cuarentena** junto a un hallazgo para sacar el archivo del sitio web y moverlo a `/var/lib/panel-quarantine`, que solo puede leer root. El panel anota el propietario y los permisos del archivo.

En **Archivos en cuarentena**:

- **Restaurar** vuelve a poner el archivo donde estaba, con su propietario y sus permisos. Se rechaza si ahora existe un archivo en esa ruta, o si la carpeta ya no existe.
- **Eliminar** borra el archivo para siempre, después de que confirmes.

Cuando eliminas un sitio web, sus archivos en cuarentena también se eliminan.

::: warning
Poner en cuarentena un archivo que el sitio web necesita, como un archivo de un plugin, puede romper el sitio web. Revisa primero el fragmento, y restaura el archivo si era una falsa alarma.
:::

### Analizar con ClamAV {#scan-with-clamav}

ClamAV es un motor de análisis adicional y opcional.

1. Instala **Antivirus ClamAV** en la página **Software**. Sus bases de datos de virus se descargan en segundo plano durante unos minutos después de la instalación.
2. En **Análisis de malware**, marca **Analizar también con ClamAV (más lento, necesita unos 1.4 GB de memoria libre)** y selecciona **Analizar ahora**.

ClamAV necesita unos 1.4 GB de memoria libre mientras analiza, así que es adecuado para servidores con 2 GB o más. Si hay menos memoria libre, el panel omite ClamAV y lo indica en el informe. ClamAV se ejecuta con la prioridad de CPU más baja y omite los archivos de más de 25 MB. Sus hallazgos se marcan con gravedad alta.

### Análisis programado de todos los sitios web {#scheduled-malware-scan}

El panel puede analizar todos los sitios web de forma programada y enviar una alerta cuando encuentra archivos sospechosos nuevos. Está desactivado hasta que lo actives.

1. Ve a **Sitios web** → (cualquier sitio) → **Análisis de malware**. La tarjeta **Análisis programado de todos los sitios web** es la misma en todos los sitios web.
2. Activa **Analizar todos los sitios web según una programación**.
3. Elige la **Frecuencia**: **Cada día** o **Cada semana**, el **Día** para un análisis semanal, y la **Hora (hora del servidor)**. De forma predeterminada se analiza cada semana, el domingo a las 03:00.
4. Deja marcado **Enviar una alerta cuando se encuentren archivos sospechosos nuevos (por los canales de Configuración → Alertas)** para recibir una alerta. Configura los canales en [Alertas](./mail-alerts).
5. Si ClamAV está instalado, puedes marcar **Analizar también con ClamAV (necesita cerca de 1,4 GB de memoria libre)**.
6. Selecciona **Guardar**.

Una programación nueva empieza en su próxima hora, no en la que acaba de pasar. **Analizar todos los sitios web ahora** inicia una ronda de inmediato.

Cómo se ejecuta una ronda:

- Analiza los sitios web uno tras otro, con la prioridad de CPU y de disco más baja (como `nice -n 19 ionice -c 3`), y actualiza el informe de análisis de cada sitio web.
- Antes de cada sitio web, comprueba si el servidor está ocupado: una carga media del último minuto de al menos uno por CPU, o menos de 150 MB de memoria disponible. Si lo está, espera y lo vuelve a comprobar cada minuto. Tras 15 minutos se pone en pausa, y lo vuelve a intentar cada hora, el mismo día, con los sitios web que aún no analizó. Si el servidor sigue ocupado cuando termina el día, la ronda se detiene: la alerta enumera lo que encontró hasta entonces, y la siguiente ronda empieza a la siguiente hora programada.
- Una ronda que corta un reinicio del panel continúa poco después, el mismo día.
- Los hallazgos nuevos son los que no informó el análisis anterior del sitio web: un archivo nuevo, o un archivo que cambió desde entonces. Al final de la ronda, una sola alerta los enumera (hasta 30 archivos). Nada se pone en cuarentena por sí solo: revisa los hallazgos en la pestaña **Análisis de malware** de cada sitio web y decide.

La tarjeta muestra el próximo análisis, el progreso de una ronda en curso, una pausa y su motivo, y el resultado de la última ronda con sus hallazgos nuevos. Cada ronda también se anota en el [registro de actividad](#activity-log).

El análisis cuesta lecturas de disco y tiempo de CPU mientras se ejecuta, con la prioridad más baja, y nada en reposo. Con ClamAV, también necesita unos 1.4 GB de memoria libre mientras ClamAV analiza.

### Bloqueo por país y bloqueo de archivos {#country-blocking-and-file-lock}

Cada sitio web también tiene el **Bloqueo por país**, que rechaza a los visitantes de los países que indiques o deja entrar solo a esos, y el **Bloqueo de archivos**, que deja el código del sitio web en solo lectura para su PHP y su cuenta SFTP, salvo las carpetas en las que tiene que escribir. Consulta [Bloqueo por país y bloqueo de archivos](./website-protection).

## Historial de inicios de sesión SSH {#ssh-sign-in-history}

La lista de inicios de sesión SSH y de intentos fallidos está en la página **Procesos**. Consulta [Inicios de sesión SSH](./system#ssh-sign-ins). Para recibir un mensaje cuando alguien inicia sesión por SSH o en el panel, o cuando los inicios de sesión SSH fallan una y otra vez, consulta [Alertas de inicio de sesión](./mail-alerts#sign-in-alerts).
