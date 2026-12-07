---
title: Registro de cambios
description: Lo que cambió en cada versión de Nefo, de la más reciente a la más antigua, y lo que conviene saber antes de actualizar.
---

# Registro de cambios

Todas las versiones de Nefo, de la más reciente a la más antigua, con lo nuevo, lo que cambió y lo que se corrigió, y lo que conviene saber antes de actualizar. Cada una enlaza a su página en GitHub, que tiene los programas para amd64 y arm64, el instalador, las sumas de verificación y su firma. Para actualizar, consulta [Actualizar](./docs/update).

::: warning Volver atrás después de una actualización
La v0.21.0, la v0.22.0, la v0.23.0, la v0.24.0, la v0.25.0, la v0.26.0, la v0.27.0 y la v0.28.0 cambian cada una el formato de la base de datos del panel la primera vez que se inician. Después, una versión anterior se niega a iniciarse con esos datos. Si es posible que quieras volver atrás, copia `/var/lib/nefo` antes de actualizar, como muestra [Actualizar](./docs/update#if-an-update-fails).
:::

## v0.28.0 {#v0-28-0}

7 de diciembre de 2026 · [Versión en GitHub](https://github.com/nefocp/nefo/releases/tag/v0.28.0)

Carpetas protegidas con contraseña y reglas de redirección para cada sitio web, redes, volúmenes y registros privados de Docker, y tareas cron que se ejecutan cada pocos segundos. El archivo que guarda las tareas cron ahora solo lo puede leer root. Lee primero **Antes de actualizar**.

**Novedades**

- **Carpetas protegidas con contraseña:** protege hasta 20 carpetas de un sitio web, como `/wp-admin/`, o `/` para el sitio entero, cada una con hasta 20 usuarios, en Nginx, Apache y OpenLiteSpeed y en todos los tipos de sitio web, incluidos los de aplicación y los de proxy inverso. Hasta 5 direcciones de una carpeta pueden quedar abiertas: para `/wp-admin/`, el panel propone dejar abierto el `admin-ajax.php` de WordPress. La contraseña se pide antes de que respondan la caché de páginas, PHP, la aplicación o el upstream. Consulta [Carpetas protegidas con contraseña](./docs/websites#password-protected-folders).
- **Reglas de redirección:** hasta 100 reglas por sitio web envían una dirección, o una dirección y todo lo que hay debajo, a una dirección completa o a una ruta del sitio, con un 301, 302, 307 o 308, en todos los dominios del sitio o en uno de ellos, con o sin la cadena de consulta. El servidor web las responde él mismo, antes que PHP, la aplicación o el upstream, y antes de la contraseña de una carpeta. Se rechazan las reglas que crearían un bucle y las reglas para la validación de Let's Encrypt o el webhook de Git. Consulta [Reglas de redirección](./docs/websites#redirect-rules).
- Las carpetas y las reglas se copian cuando clonas un sitio web (una regla que enviaba a los visitantes al dominio del sitio antiguo los envía entonces al de la copia), van en las copias de seguridad del propio sitio a partir de esta versión y en la copia de seguridad **Ajustes del panel**.
- **Redes de Docker:** crea redes bridge, con tu propia subred y puerta de enlace si quieres, o redes internas cuyos contenedores no pueden salir a internet. Conecta un contenedor a una red, con un alias, mientras se ejecuta, desconéctalo y elimina las redes que ningún contenedor usa. La pestaña **Contenedores** muestra las redes de cada contenedor. Consulta [Redes](./docs/docker#networks).
- **Volúmenes de Docker:** crea y elimina volúmenes, mira qué contenedores los usan, mide su tamaño cuando lo pidas (con la prioridad más baja) y quita los volúmenes sin usar que marques, en una tarea. Los volúmenes de los proyectos Compose y de las aplicaciones del panel nunca aparecen en esa lista. Consulta [Volúmenes](./docs/docker#volumes).
- **Registros privados de Docker:** guarda y prueba las credenciales de hasta 20 registros, como `ghcr.io`, el registro de GitLab, tu propio registro o tu cuenta de Docker Hub. El panel las usa cada vez que descarga una imagen de ese registro: **Descargar imagen**, **Ejecutar un contenedor**, los proyectos Compose y la **Tienda de aplicaciones**. Para cada comando, las escribe en una carpeta temporal que solo root puede leer y la borra después: nunca en `/root/.docker/config.json`, en una línea de comandos ni en un registro. Consulta [Registros privados](./docs/docker#private-registries).
- **Trasladar un servidor entero** también lleva las redes de Docker que creaste y los registros privados con sus credenciales. Consulta [Trasladar un servidor entero](./docs/restore-new-server#move-a-whole-server).
- **Tareas cron cada pocos segundos:** una tarea puede ejecutarse cada 5, 10, 15, 20 o 30 segundos, con un temporizador de systemd propio. Dos ejecuciones nunca se solapan. La tarea se ejecuta como su usuario y escribe en el mismo registro que las demás, y la tarea de un sitio web también tiene el filtro de puertos. Entre dos ejecuciones, no hay nada en marcha para ella. Consulta [Cada pocos segundos](./docs/system#every-few-seconds).

**Seguridad**

- `/etc/cron.d/panel` ahora solo lo puede leer root. Hasta ahora, el usuario de un sitio web podía leer el comando de todas las tareas cron, con cualquier token o contraseña escrito en él. En su primer inicio, el panel cambia los permisos del archivo sin reescribirlo.
- **Revisión de seguridad:** la comprobación del filtro de puertos también revisa las tareas cron que se ejecutan cada pocos segundos. Siguen siendo 28 comprobaciones. Consulta [El código de los sitios web y los puertos de otros programas](./docs/security-check#bind-filter).

**Cambios**

- La contraseña del sitio web de la pestaña **Bloquear acceso** es ahora la carpeta `/` de **Protección con contraseña**, con el mismo usuario y la misma contraseña.
- Las contraseñas nuevas de las carpetas protegidas, y la contraseña que algunas aplicaciones de la Tienda de aplicaciones tienen delante (como Stirling-PDF), se guardan con un hash bcrypt de coste 5, como hace `htpasswd -B`, en lugar de 10. En Nginx y Apache, una petición a una carpeta protegida tardó unos 2 ms en nuestras pruebas, en lugar de unos 45 ms.
- `PUT /api/sites/{id}/access` deja la contraseña del sitio web como está cuando la petición no lleva `auth_user`. Hasta ahora, una petición sin él, como `{}`, quitaba la contraseña. Envía `"auth_user": ""` para quitarla, o usa `/api/sites/{id}/protect`.
- Al restaurar una copia de seguridad de un sitio web hecha con esta versión o una posterior, vuelven sus carpetas protegidas con contraseña y sus reglas de redirección. Al restaurar en un sitio web que ya existe, sus propias carpetas y reglas se quedan como están.
- En el móvil, la página **Tareas cron** muestra una tarjeta por tarea en lugar de una tabla que se desplaza de lado.

**Antes de actualizar**

- La v0.28.0 cambia el formato de la base de datos del panel (consulta el aviso de arriba).
- La contraseña de cada sitio web pasa a ser su carpeta `/`, con el mismo usuario y la misma contraseña. La actualización no cambia los archivos del servidor web.
- Una contraseña puesta antes de esta versión conserva su hash antiguo, más lento: en Nginx y Apache, cada petición a su carpeta cuesta unos 45 ms de CPU. Vuelve a ponerla, aunque sea la misma, para que sea más rápida.
- Los scripts que quitan la contraseña de un sitio web con `PUT /api/sites/{id}/access` ahora deben enviar `"auth_user": ""`.
- En el primer inicio, `/etc/cron.d/panel` pasa a poder leerlo solo root: un script tuyo que lo lea como otro usuario ya no podrá hacerlo.

## v0.27.0 {#v0-27-0}

7 de diciembre de 2026 · [Versión en GitHub](https://github.com/nefocp/nefo/releases/tag/v0.27.0)

Registros DNS en ocho proveedores más, un servidor entero trasladado en una sola tarea, el inicio de sesión en WordPress desde el panel, bloqueo por país y redirección de puertos para todo el servidor, jails de fail2ban para los sitios web, bases de datos eliminadas conservadas una semana, una página de uso del disco y hasta 90 días de historial de monitorización. El código de los sitios web ya no puede escuchar en los puertos de otros programas, y las aplicaciones y los destinos reciben ahora solo la dirección del propio visitante. Lee antes **Antes de actualizar**.

**Novedades**

- **DNS en nueve proveedores:** Cloudflare, DigitalOcean, Hetzner, Vultr, Akamai (Linode), Amazon Route 53, Porkbun, Namecheap y Gandi, con hasta 20 cuentas en **Configuración** → **Proveedores de DNS**. La página **DNS** enumera las zonas de todas las cuentas, y **Apuntar el DNS aquí…**, **Configurar el correo** y los certificados comodín funcionan con cualquiera de ellas. El interruptor del proxy, el vaciado de la caché y Email Routing siguen siendo solo de Cloudflare. El panel solo se comunica con un proveedor cuando lo usas, y muestra solo los últimos caracteres de las credenciales. Consulta [DNS](./docs/dns).
- **Trasladar un servidor entero:** un nuevo tipo de copia de seguridad, **Ajustes del panel**, guarda lo que el panel configuró alrededor de los sitios web: el software, los ajustes y certificados de los sitios web, las claves SFTP, el despliegue con Git, las tareas cron, los programas en segundo plano, las reglas del firewall y las redirecciones de puertos, las jails de los sitios web, el bloqueo por país, las alertas, los almacenamientos, las programaciones de copias de seguridad y del análisis de malware, y las cuentas de DNS. En un servidor nuevo, enumera cada elemento y después instala el software, restaura los sitios web desde sus copias de seguridad en el mismo almacenamiento y aplica lo que marcaste, en una sola tarea. El bloqueo por país y las redirecciones de puertos se vuelven a comprobar primero en el servidor nuevo, como lo hace la página **Firewall y SSH**. Nunca contiene la cuenta de administrador, las claves de API ni la configuración propia del panel. Consulta [Trasladar un servidor entero](./docs/restore-new-server#move-a-whole-server).
- **Programaciones de copias de seguridad:** cada 1 a 12 horas; una programación para todos los sitios web, todas las bases de datos o todas las aplicaciones, con los que hay que omitir; y archivos que se dejan fuera de la copia de un sitio web, escritos como líneas de `.gitignore`. Las copias de seguridad programadas se ejecutan con menor prioridad de CPU y de disco. Consulta [Copias de seguridad](./docs/backups).
- **Las bases de datos eliminadas se conservan 7 días:** eliminar una base de datos MariaDB, MySQL o PostgreSQL guarda primero una copia comprimida, y **Bases de datos eliminadas** la restaura con su usuario, su contraseña y su sitio web. Las copias se pueden conservar de 1 a 90 días. Eliminar un sitio web junto con sus bases de datos las conserva de la misma forma. Consulta [Bases de datos eliminadas](./docs/databases#deleted-databases).
- **Mantenimiento de tablas:** comprobar, reparar, optimizar y analizar las tablas de una base de datos MariaDB o MySQL, y convertir tablas MyISAM y Aria a InnoDB. Limpiar una base de datos PostgreSQL con VACUUM. Consulta [Comprobar y reparar tablas](./docs/databases#tables-and-repair) y [Limpiar una base de datos PostgreSQL con VACUUM](./docs/postgresql#vacuum).
- **Registro de lentitud de PHP y límite de tiempo para cada sitio web:** PHP-FPM anota las peticiones que duran más que los segundos que elijas, con el código que estaban ejecutando, y puede detener las peticiones que duran demasiado. La pestaña **Registros** del sitio web muestra el registro de lentitud. Consulta [Peticiones lentas](./docs/websites#php-slow-log).
- **Uso del disco:** **Sistema** → **Uso del disco** analiza el disco con la prioridad más baja y muestra qué ocupa el espacio, carpeta por carpeta, con los archivos más grandes, y abre una carpeta en **Archivos**. Las demás tareas siguen ejecutándose durante el análisis. Consulta [Uso del disco](./docs/os#disk-usage).
- **Administrador de archivos:** copiar y mover archivos y carpetas (cuando un nombre ya existe: omitir, reemplazar enviando el antiguo a la papelera, o conservar ambos), el tamaño de las carpetas, cambiar el propietario, reparar el propietario y los permisos de un sitio web, y una vista previa de imágenes, vídeo y audio. Consulta [Archivos](./docs/files).
- **Monitorización:** gráficos de E/S de disco y de swap, el historial conservado 7, 30 o 90 días, y gráficos de hasta 90 días. Los puntos más antiguos se promedian, así que 90 días ocupan unos 2 MB. Consulta [Cuánto tiempo se conserva el historial](./docs/system#history-retention).
- **Alertas:** las alertas de CPU y de memoria nombran los 5 procesos que más usan. Un aviso antes de que caduque el dominio de un sitio web, consultado en los registros de dominios (desactivado de forma predeterminada). Un informe diario de las últimas 24 horas, a la hora y por los canales que elijas (desactivado de forma predeterminada). Consulta [Alertas de caducidad de dominios](./docs/mail-alerts#domain-expiry) e [Informe diario](./docs/mail-alerts#daily-report).
- **WordPress:** **WP Admin** abre el escritorio de un sitio con la sesión ya iniciada, sin su contraseña, con un código que sirve una sola vez durante un minuto (solo desde una sesión del panel, nunca con una clave de API). **Comprobar archivos** compara el núcleo y los plugins con las sumas de verificación de WordPress.org, y reinstala el núcleo de la misma versión después de una copia de seguridad. Instalar, actualizar, activar, desactivar y eliminar plugins y temas, o subir un zip. Un interruptor pide a los buscadores que no indexen un sitio. Consulta [WordPress](./docs/wordpress).
- **Jails de los sitios web en fail2ban:** bloquear durante un tiempo las direcciones que prueban muchas contraseñas de WordPress (`wp-login.php`, y `xmlrpc.php` salvo que lo dejes fuera), que piden archivos que solo buscan los atacantes o que fallan una y otra vez la contraseña de un sitio web, en Nginx, Apache y OpenLiteSpeed. Las direcciones de **Nunca bloquear** y las de Cloudflare nunca se bloquean. Consulta [Jails de los sitios web](./docs/security#website-jails).
- **Bloqueo por país en todo el servidor:** descartar las conexiones nuevas de los países que elijas, o dejar entrar solo a esos, en todos los puertos o en SSH, el panel y los sitios web. El panel rechaza los ajustes que dejarían fuera tu propia dirección o una sesión abierta en ese momento. Las reglas viven en el kernel (nftables), y ningún programa sigue en marcha para ellas. Consulta [Bloqueo por país en todo el servidor](./docs/security#server-country-blocking).
- **Redirección de puertos:** pasar un puerto de este servidor a otro de sus puertos, o a un puerto de otro host, mediante ufw. Consulta [Redirección de puertos](./docs/security#port-forwarding).
- **Análisis de malware programado de todos los sitios web:** cada día o cada semana, un sitio web cada vez y solo mientras el servidor no está ocupado, con una alerta cuando encuentra algo nuevo. Nunca pone archivos en cuarentena por su cuenta. Consulta [Análisis programado de todos los sitios web](./docs/security#scheduled-malware-scan).

**Seguridad**

- **Lo que reciben las aplicaciones y los destinos:** Nginx y Apache envían ahora al destino de un sitio web de proxy inverso, a un sitio web de aplicación y a una aplicación Docker solo la dirección del propio visitante, en `X-Forwarded-For` y `X-Real-IP`, y quitan las cabeceras de reenvío que un visitante escribe en una petición (`Forwarded`, `True-Client-IP`, `X-Client-IP` y otras). Un visitante ya no puede hacerse pasar por otra dirección para saltarse el límite de inicios de sesión de una aplicación o sus reglas por dirección. OpenLiteSpeed también las quita, con los límites que indica la documentación. Consulta [Lo que recibe la aplicación o el destino](./docs/websites#what-the-app-or-upstream-receives).
- **CF-Connecting-IP** se quita de las peticiones cuando **Los visitantes llegan a través del proxy de Cloudflare** está desactivado, así que un visitante no puede fijarla para una aplicación que la lea.
- **Puertos que un sitio web no puede ocupar:** el código de los sitios web (PHP-FPM, tareas cron, tareas de `at`, sitios web de aplicación, programas en segundo plano y los comandos que el panel ejecuta como el usuario de un sitio web) ahora solo puede escuchar en sus propios puertos. Mientras Redis, una base de datos o la aplicación de otro sitio web se reinicia, un plugin hackeado ya no puede quedarse con su puerto y recibir lo que iba dirigido a ese programa. Usa un pequeño programa del kernel (BPF), necesita systemd 249 o posterior (Ubuntu 22.04, Debian 12 y posteriores), y ningún programa sigue en marcha para ello. La revisión de seguridad indica cuándo no puede funcionar en un servidor. Consulta [El código de los sitios web y los puertos de otros programas](./docs/security-check#bind-filter).
- Los **Programas en segundo plano** tienen un campo **Puertos en los que escucha**. Los sitios web de aplicación y los programas en segundo plano ya no pueden usar los puertos de MariaDB, MySQL, PostgreSQL, Redis y Memcached.
- **Aplicaciones Docker:** un archivo Compose ya no puede unirse a los namespaces de otro contenedor ni a la red del host.
- **Revisión de seguridad:** cuatro comprobaciones más, 28 en total: el filtro de puertos, los puertos por debajo de 1024 que cualquier programa puede ocupar (`net.ipv4.ip_unprivileged_port_start`), un bloqueo por país activado pero sin cargar, y las redirecciones de puertos a una base de datos, una caché o un servicio similar. Consulta [Qué comprueba la revisión de seguridad](./docs/security-check#what-is-checked).

**Cambios**

- `DELETE /api/databases/{id}` y `DELETE /api/postgres/databases/{id}` responden ahora `202` con una tarea que primero guarda una copia. Añade `"skip_copy": true` para eliminar de inmediato, sin copia (`200`). Eliminar un sitio web con sus bases de datos también responde `202` con una tarea.
- **Configuración** → **Cloudflare** ahora es **Configuración** → **Proveedores de DNS**, y el token de Cloudflare que guardaste es su primera cuenta.
- **Requiere atención**, en el panel principal, muestra el disco a partir del 85% de ocupación (un aviso, crítico desde el 90%), y lleva a **Sistema** → **Uso del disco**.
- Un clic en un archivo de imagen, vídeo o audio en **Archivos** abre una vista previa en lugar del editor.
- El historial de CPU es ahora la media de cada minuto, no una lectura por minuto: los gráficos son más suaves y los picos breves parecen más bajos que antes.
- Nginx y Apache ponen en `X-Forwarded-For` solo la dirección del visitante, en lugar de añadirla a la lista con la que llegó la petición. Si este servidor está detrás de otro proxy o de un balanceador de carga (que no sea Cloudflare con el ajuste activado), las aplicaciones ven la dirección de ese proxy.
- Vaultwarden instalado a partir de esta versión lee la dirección del visitante de `X-Forwarded-For`, así que registra la dirección correcta también en OpenLiteSpeed. Gotify instalado a partir de esta versión confía en las cabeceras de reenvío del servidor web. Las instalaciones anteriores conservan su configuración hasta la próxima actualización de la aplicación.
- Mientras se valida un certificado mediante DNS, las demás operaciones de sitios web ya no lo esperan.
- Las copias de seguridad programadas de todos los sitios web, bases de datos o aplicaciones empiezan unos minutos después de la hora en punto, repartidas entre :05 y :25.
- Instalar fail2ban instala también nftables: lo usan los bloqueos de las jails de los sitios web y el bloqueo por país.

**Correcciones**

- En Nginx no se podía crear un sitio web con un nombre de más de 46 caracteres, contando `www.`: la prueba de la configuración fallaba. Los ajustes de Nginx del panel dejan ahora espacio para cualquier nombre de dominio.
- Eliminar un sitio web quitaba los registros de otros sitios web cuyo nombre empieza por el suyo, como `example.com.br` en el caso de `example.com`.
- Una contraseña de MariaDB o MySQL con `#` rompía la propia conexión del panel como ese usuario, por ejemplo durante una actualización.
- La reparación de una tabla dañada podía omitirse sin dar error, y la conversión de tablas a InnoDB omitía las tablas dañadas sin decirlo.
- Justo después de terminar una tarea, iniciar otra podía rechazarse durante un momento por estar ocupado.
- En un servidor sin el comando `iptables`, como Debian 12 sin ufw, los bloqueos de fail2ban fallaban sin decir nada: su acción de bloqueo predeterminada necesita ese comando. Ahora el panel hace que fail2ban bloquee mediante nftables en esos servidores.

**Antes de actualizar**

- La v0.27.0 cambia el formato de la base de datos del panel (consulta el aviso de arriba).
- Tu token de Cloudflare pasa a ser la primera cuenta de **Configuración** → **Proveedores de DNS**. No tienes que hacer nada.
- Los scripts que eliminan bases de datos mediante la API reciben ahora `202` y una tarea, y la eliminación se rechaza cuando el disco no tiene espacio para la copia. Añade `"skip_copy": true` para eliminar de inmediato, como antes.
- En su primer inicio, la v0.27.0 reescribe la configuración del servidor web de los sitios web para las cabeceras de reenvío, y recarga el servidor web una vez. En Nginx, `/etc/nginx/conf.d/panel.conf` recibe `server_names_hash_bucket_size 512;`, salvo que tus propios archivos `nginx.conf`, `conf.d` o `sites-enabled` ya lo definan.
- Una aplicación detrás de Cloudflare que lee `CF-Connecting-IP`, como Umami, solo ve las direcciones de los visitantes con **Los visitantes llegan a través del proxy de Cloudflare** activado.
- Las tareas cron de un sitio web, y lo que el usuario de un sitio web le pasa a `at`, ya no pueden escuchar en un puerto. Una tarea que inicia un servidor, como `@reboot node server.js`, falla después de la actualización: ejecuta ese programa en **Programas en segundo plano**, con sus puertos, o como un sitio web de aplicación.
- En su primer inicio, la v0.27.0 da a PHP-FPM, cron y at el filtro de puertos (un drop-in, `/etc/systemd/system/<unit>.d/nefo-bind.conf`) y lo aplica a los servicios en marcha sin reiniciarlos. Un programa en segundo plano creado antes de la v0.27.0 todavía puede escuchar en cualquier puerto hasta que el panel lo vea en marcha y conozca sus puertos, o hasta que rellenes **Puertos en los que escucha** y guardes.

## v0.26.0 {#v0-26-0}

6 de diciembre de 2026 · [Versión en GitHub](https://github.com/nefocp/nefo/releases/tag/v0.26.0)

phpMyAdmin y Adminer en su propio puerto, un acceso a Redis para cada sitio web y la segunda parte de la revisión del panel: el usuario de un sitio web ya no puede quedarse con un puerto que el panel o el servidor web dejan libre, ni llegar a otros sitios web a través de un Redis compartido. Lee antes **Antes de actualizar**.

**Novedades**

- **phpMyAdmin y Adminer en su propio puerto:** ahora se abren en el puerto de las herramientas de bases de datos (el puerto del panel + 1, u otro puerto libre), bajo `/dbtools/`, y nunca en la dirección del propio panel, así que una página que muestren no puede actuar como el panel. El panel los abre con un ticket de un solo uso ligado a tu sesión, y al cerrar sesión se cierran. ufw deja entrar a ese puerto a quien deja entrar al puerto del panel, y **Configuración** lo muestra. Los marcadores antiguos llevan a **Bases de datos**. Consulta [El puerto de las herramientas de bases de datos](./docs/databases#tools-port).
- **Un acceso a Redis para cada sitio web:** **Proteger Redis…** le pone una contraseña a Redis y rechaza sus comandos de administración. Después, **Dar a un sitio web su propio acceso** crea un usuario de Redis que solo llega a sus propias claves, en su propia base de datos, con las líneas que hay que pegar en `wp-config.php`. El Redis que se instale a partir de ahora queda protegido desde el principio. Consulta [Quién puede usar Redis](./docs/databases#redis-access).
- **Revisión de seguridad: programas almacenados que se ejecutan como otra cuenta.** Los procedimientos, funciones, triggers, eventos y vistas importados antes de la v0.25.0 todavía pueden ejecutarse como `root` y llegar a otras bases de datos. La revisión los lista, y el panel puede pasarlos a la cuenta de importación propia de la base de datos, uno por uno, conservando el original si falla. Para los que no puede cambiar con seguridad, la documentación explica cómo hacerlo a mano. Consulta [Programas almacenados que se ejecutan como otra cuenta](./docs/security-check#db-definers).
- **Revisión de seguridad:** un aviso cuando dos o más sitios web que ejecutan código comparten un Redis sin contraseña, o Memcached. La revisión tiene ahora 24 comprobaciones.

**Seguridad**

- **Los puertos del panel siguen ocupados:** systemd mantiene ahora el puerto del panel y el puerto de las herramientas de bases de datos (unidades `nefo.socket` y `nefo-tools.socket`), así que ningún otro programa del servidor puede ocuparlos mientras el panel se reinicia o se actualiza. Consulta [Los puertos del panel siguen ocupados](./docs/security#socket-activation).
- **Los servidores internos de phpMyAdmin y Adminer** escuchaban en un puerto aleatorio de 127.0.0.1. Cuando quedaba libre, por ejemplo mientras el servidor web se recargaba, el usuario de un sitio web podía ocuparlo, recibir las peticiones con el token secreto de las herramientas o impedir que el servidor web arrancara. Ahora escuchan en un socket Unix dentro de una carpeta que solo root puede usar (Nginx), en el puerto 80 de 127.0.0.2 y 127.0.0.3 (Apache) o en un puerto por debajo de 1024 (OpenLiteSpeed), y el panel no les envía nada hasta comprobar que quien escucha ahí es el propio servidor web.
- **Webhooks de los despliegues desde Git:** el receptor del panel pasó de 127.0.0.1:7809 a un socket Unix, así que el usuario de un sitio web ya no puede recibir los webhooks de otros sitios web (GitLab envía el secreto tal cual), ni lanzar sus despliegues ni impedirlos. Un webhook que llega mientras el panel está detenido recibe un error, y el sitio web sigue funcionando.
- **Redis:** la página de Redis del panel solo se conecta a Redis por su socket Unix, y nunca envía una contraseña por TCP a un programa que no se ejecute como Redis.
- **Moodle y Drupal** creaban algunos de los archivos que generan al funcionar (PHP compilado en la caché de Moodle, plantillas compiladas de Drupal) con permiso de escritura para todos los usuarios del servidor, así que el usuario de otro sitio web podía cambiar el PHP que ejecuta el sitio. Ahora el panel añade unas líneas a su `config.php` o `settings.php` para que dejen de hacerlo, y corrige los archivos de los sitios que ya existen.

**Correcciones**

- Docker Compose no se podía instalar en Debian 12, así que las aplicaciones Docker fallaban allí. Ahora el panel toma el plugin Compose del repositorio del propio Docker, limitado a ese único paquete y verificado con la clave de firma de Docker; Docker en sí sigue viniendo de Debian. En Debian 13 faltaba el comando `docker` después de instalar Docker.
- La cabecera de la revisión de seguridad decía "Todavía no se revisó" junto a la hora de la última revisión.

**Antes de actualizar**

- La v0.26.0 cambia el formato de la base de datos del panel (consulta el aviso de arriba).
- La actualización desde la v0.25.0 es la última que deja libre el puerto del panel unos segundos mientras el panel se reinicia, como hacían todas las actualizaciones hasta ahora: la v0.25.0 no puede traspasarlo. Unos segundos después de iniciarse, la v0.26.0 se reinicia una vez por sí sola para pasar a sus unidades de socket, y a partir de entonces systemd mantiene el puerto ocupado.
- phpMyAdmin y Adminer necesitan el puerto nuevo abierto en tu firewall. El panel lo abre en ufw por su cuenta. Con firewalld o el firewall de tu proveedor, ábrelo tú: `nefo info` lo muestra en la línea **Tools:**, y **Abrir en phpMyAdmin** indica el puerto cuando tu navegador no llega a él.
- El Redis que ya está instalado no cambia: sigue sin contraseña hasta que elijas **Proteger Redis…**. Entonces, los sitios web de WordPress que lo usan necesitan las líneas nuevas en `wp-config.php`. Añade primero `define( 'WP_REDIS_GRACEFUL', true );`, para que sigan funcionando mientras tanto.
- No hay que cambiar nada en GitHub, GitLab ni Gitea: la configuración de los sitios web apunta al nuevo receptor de webhooks después del primer inicio de la v0.26.0.

## v0.25.0 {#v0-25-0}

5 de diciembre de 2026 · [Versión en GitHub](https://github.com/nefocp/nefo/releases/tag/v0.25.0)

La dirección real del visitante detrás del proxy de Cloudflare, y una versión de seguridad. Una revisión del panel encontró formas de que el usuario de un sitio web, un archivo importado, una copia de seguridad o una clave de API de solo lectura llegaran más lejos de lo debido. Todas se corrigen en esta versión: actualiza pronto y lee antes **Antes de actualizar**.

**Novedades**

- **Los visitantes llegan a través del proxy de Cloudflare:** un interruptor para cada sitio web, en **Bloquear acceso**. Cuando está activado, el servidor web toma la dirección del visitante de la cabecera `CF-Connecting-IP`, pero solo en las peticiones que llegan desde direcciones de Cloudflare. Así, el registro de accesos, PHP, las direcciones bloqueadas, el límite de peticiones, las estadísticas de tráfico y las aplicaciones ven al visitante en lugar de a Cloudflare. Funciona con Nginx y Apache. OpenLiteSpeed solo puede hacerlo para todo el servidor, así que allí no se ofrece. Mientras un sitio web lo use, el panel actualiza la lista de direcciones de Cloudflare una vez al mes. Consulta [Detrás del proxy de Cloudflare](./docs/websites#behind-cloudflare-s-proxy).

**Seguridad**

- **Las importaciones SQL** (subir una base de datos, importar un sitio web, restaurar una copia de seguridad) ejecutaban el cliente `mysql` como root, así que un volcado podía usar los comandos propios del cliente: `\!` daba una shell de root y `LOAD DATA LOCAL INFILE` podía leer cualquier archivo del servidor. Ambos están ahora desactivados, y la importación se detiene indicando el número de línea. Los procedimientos, funciones, triggers, eventos y vistas de un volcado importado pertenecen ahora a la cuenta de importación propia de la base de datos, no a la cuenta que nombra el volcado (`root`, por ejemplo), así que solo pueden acceder a su propia base de datos. Además, los permisos de los usuarios de bases de datos sobre nombres con `_` alcanzaban también otras bases de datos (en los permisos de MySQL, `_` coincide con cualquier carácter): el panel los corrige al iniciarse.
- **Las copias de seguridad encontradas en un almacenamiento** ya no reciben la misma confianza que las del propio panel. Antes de restaurar, lees lo que la copia va a configurar, y sus propias directivas de Nginx y un proxy inverso hacia una dirección de este servidor solo se usan si los marcas. Una copia de sitio web encontrada carga solo sus propias bases de datos, los archivos que el archivo comprimido asigna a root o marca como setuid pasan al usuario del sitio web, y los enlaces que apuntan fuera del sitio web se omiten. Una copia llamada `.enc` que no está cifrada se rechaza, y una copia sin cifrar en un almacenamiento que cifra solo se lista después de que lo confirmes. Consulta [Copias de seguridad encontradas en un almacenamiento](./docs/backups#found-backups).
- **Copias de seguridad de aplicaciones:** una restauración toma del archivo solo los datos de la aplicación y rechaza enlaces en lugar de las carpetas de la aplicación. El archivo Compose y los secretos de la aplicación se comprueban antes de cada inicio.
- **Enlaces colocados por el usuario de un sitio web:** el panel trabaja como root en las carpetas de los sitios web, y un enlace simbólico colocado por el usuario PHP o SFTP de un sitio web podía hacer que el bloqueo de archivos, la instalación de una aplicación (WooCommerce, Moodle y otras), el envío de un staging de WordPress, la importación de un sitio web, la extracción de un archivo comprimido o el gestor de archivos cambiaran archivos fuera del sitio web. Ahora se niegan a pasar por un enlace. Nginx sirve un archivo a través de un enlace solo cuando el enlace y el archivo tienen el mismo propietario, así que un sitio web no puede servir los archivos de otro. Una tubería con nombre (FIFO) ya no bloquea una descarga, una copia de seguridad ni el análisis de malware.
- **OpenLiteSpeed** tomaba la dirección del visitante de la cabecera `X-Forwarded-For`, `X-Real-IP` o `CF-Connecting-IP`, que cualquier visitante puede enviar, así que se podían eludir las direcciones bloqueadas y el bloqueo por países. Ahora usa la dirección de la conexión; el panel corrige la configuración del servidor al iniciarse. Además, las líneas del `.htaccess` de un sitio web con caracteres de control, o con un `CacheKeyModify` distinto del del plugin LiteSpeed Cache, podían añadir ajustes propios a la configuración de OpenLiteSpeed del sitio web: ahora se omiten.
- **Inicio de sesión:** muchos intentos enviados a la vez podían comprobarse todos antes de que contara el primer fallo, superando el límite de 5 intentos fallidos. Ahora cada intento se cuenta antes de comprobarlo, y los que sobran reciben "Hay demasiados intentos de inicio de sesión a la vez" sin contar como fallos. Lo mismo vale para el código 2FA y los formularios que vuelven a pedir tu contraseña.
- **Claves de API:** una clave de solo lectura ahora solo lee estados y listas. Ya no puede leer registros, el registro de actividad, tareas, procesos, tareas cron, archivos ni nada que contenga una contraseña. Crear una clave pide tu contraseña, y tu código 2FA si está activado. Cambiar la contraseña también revoca tus claves de API, salvo que desmarques **Revocar también mis claves de API**, y `nefo reset-password` también lo hace (`--keep-api-keys` las conserva). Una terminal abierta se cierra cuando cierras sesión o cambias la contraseña. Consulta [Claves de API](./docs/api).
- **phpMyAdmin y Adminer:** un valor de una base de datos (una imagen SVG, por ejemplo) mostrado o descargado a través de ellos podía ejecutar un script en la dirección del panel. Lo que envían que no es una de sus propias páginas o archivos ahora va aislado (sandbox) o como descarga, y el transformation wrapper de phpMyAdmin se rechaza salvo para imágenes.
- **Actualizaciones:** una versión ahora firma también su número de versión. `nefo update` y **Buscar actualizaciones** rechazan una versión que no sea más reciente que la que usas (`nefo update --downgrade` cuando de verdad lo quieras), así que quien pueda servir archivos de versiones antiguas no puede devolver tu panel a una versión con errores conocidos. Consulta [Cómo se verifican las versiones](./docs/update#how-releases-are-verified).
- **Almacenamiento SFTP:** cuando guardas un almacenamiento cuyo servidor muestra ahora una clave de host distinta de la de confianza, el panel se detiene antes de enviar la contraseña o la clave, y muestra ambas huellas. Elige **Confiar en la clave nueva y guardar** solo si esperabas el cambio.
- Una copia cifrada cuya cabecera pide parámetros de scrypt extremos se rechaza, en lugar de hacer que una restauración consuma mucha memoria y tiempo.

**Cambios**

- Cuando el bloqueo de archivos no se puede volver a poner tras un cambio, el sitio web muestra **Sin bloquear: no se pudo volver a bloquear** con un botón **Volver a bloquear**, en lugar de parecer bloqueado, y el panel lo vuelve a intentar cada hora.

**Correcciones**

- La instalación de Laravel o Drupal fallaba ("//vendor/composer does not exist") porque Composer se ejecutaba en `/`.

**Antes de actualizar**

- La v0.25.0 cambia el formato de la base de datos del panel (consulta el aviso de arriba), y las versiones hasta la v0.24.1 no firman su número de versión, así que `nefo update` las rechaza. Volver atrás significa instalar la versión anterior a mano, con la copia de `/var/lib/nefo` que hiciste antes de actualizar.
- La primera vez que se inicia, la v0.25.0 reescribe la configuración de Nginx y OpenLiteSpeed de los sitios web y corrige los permisos de las bases de datos. Los sitios web siguen funcionando.
- Los sitios web restaurados antes de esta actualización desde una copia de seguridad encontrada en un almacenamiento se configuraron con todo lo que pedía la copia, incluidas sus propias directivas de Nginx y la dirección del proxy, y el panel ahora cuenta esas copias como propias. Si restauraste una copia que no hiciste tú, revisa esos sitios web.
- Importar un volcado con comandos del cliente `mysql` (líneas que empiezan por `\`, como `\!` o `\.`) o con `LOAD DATA LOCAL INFILE` ahora se detiene con un error. Los volcados hechos con `mysqldump`, phpMyAdmin y otros paneles no los tienen. Un procedimiento que lee otra base de datos deja de funcionar, porque ahora se ejecuta con la cuenta de importación de su propia base de datos.
- Los scripts que leen registros o archivos con una clave de API de solo lectura necesitan ahora una clave de acceso completo, y crear una clave mediante la API necesita `password` (y `code` con 2FA).

## v0.24.1 {#v0-24-1}

28 de noviembre de 2026 · [Versión en GitHub](https://github.com/nefocp/nefo/releases/tag/v0.24.1)

Copias de seguridad de sitios web que recuperan los sitios de aplicación y de proxy inverso, una revisión de seguridad más rápida y correcciones para los siete idiomas.

**Cambios**

- **La copia de seguridad de un sitio web guarda el tipo del sitio,** así que, al restaurarla en un servidor que no tiene ese sitio, un sitio de aplicación (Node.js, Python, Java) vuelve con su entorno de ejecución, su comando de inicio, su puerto y su límite de memoria, y un sitio de proxy inverso vuelve con su dirección y sus opciones. Instala antes el entorno de ejecución de la aplicación en la página **Software**. Las copias hechas con versiones anteriores siguen volviendo como sitios estáticos. La copia de un sitio de aplicación Docker se rechaza, con los pasos a seguir: instala primero la aplicación desde la tienda de aplicaciones y luego restaura la copia de seguridad de la aplicación. Consulta [Restaurar en un servidor nuevo](./docs/restore-new-server).
- **La revisión de seguridad ejecuta sus comprobaciones a la vez,** con un máximo de 5 segundos para cada programa al que consulta y 25 segundos para toda la revisión. Una comprobación que no termina a tiempo se marca como **resultado parcial** en lugar de frenar a las demás. Consulta [Revisión de seguridad](./docs/security-check).

**Correcciones**

- En un servidor con mucha carga, la revisión de seguridad podía tardar mucho y terminar con un error del servidor.
- En un contenedor con límite de memoria, el panel principal contaba como usada la caché de páginas y la memoria que el kernel libera cuando los programas la necesitan, así que la memoria parecía casi llena después de una copia de seguridad o de una descarga grande. Los ajustes de swap ahora también muestran la memoria del contenedor.
- En un servidor con el repositorio de PHP, el PHP más reciente del repositorio (8.6 en Ubuntu 24.04) se tomaba por la versión de PHP propia de la distribución: la página **Software** confundía de dónde venía cada una, y un servidor web instalado después recibía esa versión en lugar de la de la distribución.
- Las aplicaciones que agrega un catálogo más reciente de la tienda de aplicaciones no tenían logotipo fuera de la página de la tienda.
- En los idiomas con textos más largos, el menú de la cuenta cortaba la lista de idiomas (ahora tiene dos columnas), las pestañas del panel de un sitio web cortaban sus nombres (ahora ocupan dos líneas) y la barra superior podía pasar a una segunda línea en una pantalla estrecha.
- Se corrigieron algunos textos de la interfaz en chino, ruso e indonesio.

## v0.24.0 {#v0-24-0}

27 de noviembre de 2026 · [Versión en GitHub](https://github.com/nefocp/nefo/releases/tag/v0.24.0)

Siete idiomas de interfaz, copias de seguridad en Google Drive, restauración en un servidor nuevo y una revisión de seguridad.

**Novedades**

- **La interfaz en siete idiomas:** chino, español, portugués, ruso e indonesio junto al inglés y el vietnamita, incluidos los textos de la tienda de aplicaciones. Cada idioma es un archivo aparte que el navegador descarga solo cuando se usa, y los archivos de la interfaz se envían ahora comprimidos con gzip: el script principal pasa de 478 KB a 163 KB.
- **Copias de seguridad en Google Drive,** con un cliente OAuth propio, un inicio de sesión con un código de dispositivo, acceso solo a los archivos que crea el panel y subidas que se reanudan tras una interrupción. Consulta [Google Drive](./docs/backups#google-drive).
- **Copias remotas cifradas:** cada almacenamiento (S3, SFTP, Google Drive) puede cifrar con una frase de contraseña las copias de seguridad que recibe: scrypt y AES-256-GCM en bloques numerados, así que una copia cortada o modificada se rechaza. `nefo decrypt-backup` abre una copia a mano. Consulta [Cifrar las copias](./docs/backups#encrypt-the-copies).
- **Restauración en un servidor nuevo:** **Buscar copias de seguridad** enumera las copias de seguridad de un almacenamiento que este panel no conoce, y una restauración crea un sitio web que todavía no existe, con su dominio, sus alias, su versión de PHP, sus archivos y sus bases de datos con sus contraseñas. Restaurar la copia de seguridad de un sitio web eliminado lo vuelve a crear de la misma forma. Consulta [Restaurar en un servidor nuevo](./docs/restore-new-server).
- **Sitios web:** clonar sitios web de aplicaciones Node.js, Python y Docker, y sitios web con bases de datos PostgreSQL. Al eliminar un sitio web se pueden conservar sus bases de datos, y de forma predeterminada se hace antes una copia de seguridad. Un tipo de sitio web nuevo, el proxy inverso, reenvía a cualquier dirección, en Nginx, Apache y OpenLiteSpeed. Consulta [Sitios web](./docs/websites#reverse-proxy-websites).
- **Revisión de seguridad:** 22 comprobaciones rápidas del servidor (SSH, firewall, actualizaciones, bases de datos o Redis abiertos a internet, puertos de Docker que se saltan ufw, archivos accesibles por HTTP, certificados, ajustes de PHP…), cada una con un enlace a la solución, cuando la pidas o a diario. Consulta [Revisión de seguridad](./docs/security-check).
- **Alertas de inicio de sesión** para los inicios de sesión SSH (todos, o solo desde una dirección nueva), las rachas de inicios de sesión SSH fallidos y los inicios de sesión en el panel. Consulta [Alertas de inicio de sesión](./docs/mail-alerts#sign-in-alerts).
- **Bloqueo por país** por sitio web, con los datos de países gratuitos de DB-IP, que se descargan solo cuando un sitio web lo usa. También funciona en sitios web de proxy inverso. Consulta [Bloqueo por país y bloqueo de archivos](./docs/website-protection).
- **Un bloqueo de archivos** por sitio web: su código pasa a ser de solo lectura para su PHP y su cuenta SFTP, salvo las carpetas en las que debe escribir, con una alerta diaria opcional cuando cambian archivos PHP. `nefo unlock-files` devuelve los archivos antes de quitar Nefo.
- **Bases de datos:** MariaDB 11.4, 11.8 y 12.3 LTS del repositorio de MariaDB, y una actualización en el mismo lugar con un volcado previo y una vuelta atrás si falla; un cambio entre MariaDB y MySQL que traslada las bases de datos; rotación del registro de consultas lentas. Consulta [Bases de datos](./docs/databases#mariadb-versions).
- **PostgreSQL:** versiones de la 15 a la 19 del proyecto PostgreSQL, acceso remoto por base de datos (TLS, scram-sha-256, una regla de firewall por dirección) y una actualización de versión mayor con un volcado previo y una vuelta atrás. Los volcados que conservan las actualizaciones se enumeran, con un botón para eliminarlos. Consulta [PostgreSQL](./docs/postgresql).
- **Registros de correo en la página DNS:** MX, un único registro SPF combinado y DMARC para Google Workspace, Microsoft 365, Zoho Mail, Cloudflare Email Routing u otro proveedor, a través de Cloudflare. Consulta [DNS (Cloudflare)](./docs/dns#set-up-email-records).
- **Software:** Java (OpenJDK 17, 21 y 25) para los sitios web de aplicaciones, el ionCube Loader para cada versión de PHP, y PHP 8.6, que se ofrece por sí solo en cuanto el repositorio de PHP lo tenga. Consulta [Software](./docs/software).
- **Tienda de aplicaciones:** 15 aplicaciones más, 42 en total: Grafana, ntfy, Gotify, Memos, linkding, Navidrome, Vikunja, Actual Budget, changedetection.io, Healthchecks, listmonk, Kanboard, FreshRSS, Jellyfin y Mealie. Consulta [Tienda de aplicaciones](./docs/apps).

**Cambios**

- Las cifras de memoria siguen el límite de memoria propio de un contenedor (LXC), en el panel principal, en las alertas, en la configuración inicial y en las comprobaciones de la tienda de aplicaciones.
- Se corrigieron las cifras de disco de la página de configuración inicial, que ahora cuentan las listas de paquetes de apt en un servidor que nunca las descargó.
- Un catálogo de la tienda de aplicaciones más reciente con aplicaciones que un panel más antiguo no puede ejecutar deja fuera solo esas aplicaciones. Las aplicaciones que agrega un catálogo más reciente muestran su nombre en todas partes.

**Correcciones**

- No se podía instalar PHP 8.5, porque OPcache ya no tiene un paquete propio.
- En Ubuntu 26.04, la instalación de PostgreSQL (u otro servicio) podía fallar mientras systemd se volvía a ejecutar a sí mismo después de apt. Ahora el panel reintenta `systemctl` mientras no se puede contactar con systemd.
- El firewall web se ofrecía donde la distribución no tiene un módulo ModSecurity para el servidor web (Ubuntu 22.04 con Nginx). Ahora se muestra como no disponible, con el motivo.
- El texto de la página vacía de WordPress terminaba a mitad de una frase.

## v0.23.0 {#v0-23-0}

26 de noviembre de 2026 · [Versión en GitHub](https://github.com/nefocp/nefo/releases/tag/v0.23.0)

Claves de API, importación de sitios web, una página de configuración inicial, y más servidores de bases de datos y versiones de PHP.

**Novedades**

- **Claves de API** para tus propios scripts, en **Configuración** → **Claves de API**: de solo lectura o de acceso completo, con una lista de direcciones permitidas y una fecha de caducidad. Una clave se envía en un encabezado `Authorization: Bearer` y solo se guarda como hash, y una clave incorrecta cuenta como un inicio de sesión fallido. Ninguna clave puede abrir la terminal, Adminer, phpMyAdmin, la cuenta ni las propias claves. Una clave de solo lectura no puede leer contraseñas, archivos, exportaciones ni descargas de copias de seguridad. Consulta [Claves de API](./docs/api).
- **Importar sitios web** desde una copia de seguridad completa de cPanel (sitios web, bases de datos con sus usuarios y contraseñas, certificados y tareas cron), o desde un archivo comprimido del sitio y volcados SQL hechos por aaPanel u otro servidor. Se rechazan los archivos comprimidos hostiles, los volcados de MySQL 8 se adaptan para MariaDB, y una importación fallida quita todo lo que creó. Consulta [Importar sitios web](./docs/import).
- **Una página de configuración inicial** en el primer inicio de sesión: elige en una sola página el servidor web, las versiones de PHP, el servidor de bases de datos y los extras, mira aproximadamente cuánta memoria y cuánto disco necesitan, e instálalos como una sola tarea. `nefo setup` hace lo mismo en la línea de comandos, y el instalador acepta las mismas opciones. Sin opciones, el instalador se comporta como antes. Consulta [Primeros pasos](./docs/first-steps#set-up-the-server).
- **MySQL 8.4 LTS** como alternativa a MariaDB (uno u otro por servidor), desde el repositorio de Oracle con su clave fijada. Solo se ofrece en servidores amd64.
- **phpMyAdmin**, accesible solo a través del inicio de sesión del panel.
- **PostgreSQL** en la página **Bases de datos**: bases de datos, propietarios, importación y exportación, y copias de seguridad.
- **Memcached**, que solo escucha en el propio servidor, sin UDP.
- **PHP 5.6 a 7.3**, para sitios web trasladados desde servidores más antiguos. Solo se instalan después de que lo confirmes, y nunca pueden ser la única versión de PHP del servidor.
- **Marcas de fin de vida útil para PHP:** una versión que ya no tiene el soporte de seguridad de PHP se marca en la página **Software** y en sus sitios web. La versión de PHP propia de tu distribución nunca se marca, porque la distribución la sigue parcheando. Consulta [Software](./docs/software#end-of-life).
- **Composer** y **WP-CLI** en la página **Software**.

**Cambios**

- En Ubuntu, las versiones adicionales de PHP vienen ahora de `packages.sury.org`, porque `ppa:ondrej/php` ya no recibe actualizaciones. Un servidor que tiene el PPA cambia una sola vez, cuando se inicia el panel: los archivos de fuente del PPA se mueven a `/var/lib/nefo/apt-backup`, no se instala ni se quita nada, y los paquetes de PHP instalados se actualizan desde la fuente nueva después del siguiente `apt-get update`.

**Correcciones**

- Un sitio web creado como suspendido ahora también se guarda como suspendido.
- Las carpetas que crea el panel para otros programas ya no reciben los permisos estrictos propios del panel (umask 077).
- La versión de PHP propia de la distribución se reconoce en un servidor recién instalado, antes de que apt haya descargado sus listas de paquetes.
- Un `@` solo (el propio dominio) ya no rompe un mensaje en la página DNS.
- Una tarea que se bloquea ahora escribe su traza de pila en el registro del panel.

## v0.22.0 {#v0-22-0}

26 de noviembre de 2026 · [Versión en GitHub](https://github.com/nefocp/nefo/releases/tag/v0.22.0)

Monitoreo de sitios web, más canales de alertas y DNS de Cloudflare.

**Novedades**

- **Monitoreo de sitios web:** cada sitio web se comprueba cada 1 a 10 minutos (el código de estado, una palabra clave opcional y la caducidad del certificado). Un sitio web cuenta como caído tras dos comprobaciones fallidas, y recibes una alerta cuando se cae y cuando vuelve. El panel muestra la disponibilidad en 24 horas y en 7 días, los tiempos de respuesta y los fallos recientes. Las solicitudes de monitoreo no se cuentan en las estadísticas de tráfico. Consulta [Monitoreo](./docs/websites#monitoring).
- **Alertas por Discord, Slack y webhook.** Los webhooks se firman con HMAC-SHA256. Las URL guardadas se ocultan, y al enviar una alerta se rechazan las direcciones del propio servidor, las de enlace local y las de metadatos de la nube. Consulta [Correo y alertas](./docs/mail-alerts).
- **Una página DNS para las zonas de Cloudflare:** enumera, agrega, edita y elimina registros, activa o desactiva el proxy, vacía la caché y apunta el dominio de un sitio web a este servidor con una vista previa antes. Consulta [DNS (Cloudflare)](./docs/dns).

## v0.21.0 {#v0-21-0}

26 de noviembre de 2026 · [Versión en GitHub](https://github.com/nefocp/nefo/releases/tag/v0.21.0)

Herramientas del sistema, claves SSH y más opciones para los sitios web.

**Novedades**

- **Una página Sistema:** actualizaciones del sistema operativo (con las de seguridad marcadas, instalar todas o solo las de seguridad, actualizaciones de seguridad automáticas y un aviso cuando hace falta reiniciar), un archivo de swap y swappiness, la zona horaria, la sincronización del reloj, el nombre de host, TCP BBR y la limpieza del disco. La búsqueda de actualizaciones en segundo plano espera 30 minutos después de que se inicia el panel, y reutiliza las listas de paquetes actualizadas en las últimas 6 horas. Consulta [Sistema](./docs/os).
- **Claves SSH** en la página **Firewall y SSH**: enumerar, agregar y quitar. Se rechazan las claves privadas, las claves débiles y los duplicados, y no se puede quitar la última vía de entrada.
- **Sitios web:** desactivar HTTPS y eliminar el certificado, en los tres servidores web; HSTS, con `includeSubDomains` como opción; una caché de páginas por sitio web PHP en Nginx, con un botón para vaciarla; clonar un sitio web PHP o estático con sus archivos, ajustes y bases de datos; pasar una copia de staging de WordPress al sitio web en producción, después de una copia de seguridad.

**Correcciones**

- Las ejecuciones de apt del propio panel nunca se solapan, y espera al bloqueo de apt de otro programa en lugar de fallar.
- En un contenedor donde `/etc/hosts` está montado con bind, el nombre de host se escribe en el propio archivo. Un nombre de host que el sistema rechaza da un error claro.

## v0.20.2 {#v0-20-2}

26 de noviembre de 2026 · [Versión en GitHub](https://github.com/nefocp/nefo/releases/tag/v0.20.2)

**Cambios**

- Nginx ahora comprime CSS, JavaScript, SVG y fuentes. Debian y Ubuntu activan la compresión solo para HTML, así que estos archivos se enviaban sin comprimir. Los ajustes que ya tiene `nginx.conf` se dejan como están. Los servidores existentes reciben el cambio cuando se inicia el panel actualizado.

**Correcciones**

- Cada versión trae ahora el catálogo firmado de la tienda de aplicaciones. Antes, los paneles lo buscaban una vez al día y anotaban en el registro un HTTP 404.

## v0.20.1 {#v0-20-1}

26 de noviembre de 2026 · [Versión en GitHub](https://github.com/nefocp/nefo/releases/tag/v0.20.1)

**Correcciones**

- El instalador fallaba en todos los sistemas compatibles: leía la versión del sistema de `/etc/os-release` en lugar de la suya propia, e intentaba descargar una versión que no existe. Después de la corrección se probó en servidores Ubuntu 24.04 y Debian 12 recién instalados.

## v0.20.0 {#v0-20-0}

26 de noviembre de 2026 · [Etiqueta en GitHub](https://github.com/nefocp/nefo/releases/tag/v0.20.0)

La primera versión pública. Su instalador fallaba (corregido en la v0.20.1), y GitHub no tiene archivos de versión para ella, solo la etiqueta. Instala una versión más reciente.

Incluía sitios web en Nginx, Apache u OpenLiteSpeed con PHP-FPM, aplicaciones Node.js y Python, certificados de Let's Encrypt, despliegues desde Git y las herramientas de WordPress; la tienda de aplicaciones con aplicaciones PHP y Docker; MariaDB, Redis, el administrador de archivos, la terminal web y las copias de seguridad en almacenamiento compatible con S3 y SFTP; el firewall (ufw), fail2ban y los ajustes de SSH con protecciones contra quedarse fuera, el firewall de aplicaciones web y el escáner de malware; las versiones firmadas y `nefo update`; y la interfaz en inglés y vietnamita.
