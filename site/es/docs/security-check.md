---
title: Revisión de seguridad
description: La revisión de seguridad de Nefo encuentra los ajustes que dejan un servidor expuesto (SSH, firewall, actualizaciones, bases de datos abiertas, puertos de Docker, archivos expuestos, certificados, PHP) y enlaza cada hallazgo con su corrección, cuando la inicias o a diario.
---

# Revisión de seguridad

La revisión de seguridad, nueva en v0.24.0, ejecuta 28 comprobaciones rápidas del servidor: SSH que acepta contraseñas, un firewall desactivado, actualizaciones de seguridad pendientes, una base de datos o Redis abiertos a internet, puertos de Docker que se saltan ufw, archivos de sitios web que cualquiera puede descargar, certificados a punto de caducar y ajustes de PHP. Cada hallazgo tiene una gravedad y un botón que lleva a la página que lo corrige.

Se ejecuta cuando la inicias y, de forma predeterminada, una vez al día. No envía nada fuera de tu servidor. Abre **Revisión de seguridad** en el grupo **Seguridad** del menú de la izquierda.

## Ejecutar la revisión {#run-the-check}

1. Haz clic en **Ejecutar la revisión**. Tarda unos segundos.
2. Lee los hallazgos en la pestaña **Pendientes**. Cada uno tiene una gravedad:
   - **Crítico**: corrígelo ahora. Por ejemplo, root puede iniciar sesión por SSH con contraseña, o un sitio web sirve un volcado de una base de datos.
   - **Aviso**: corrígelo pronto. Por ejemplo, el firewall está desactivado o hay actualizaciones de seguridad pendientes.
   - **Nota**: conviene saberlo, y a menudo está bien así. Por ejemplo, SSH escucha en el puerto 22.
3. Haz clic en el botón de un hallazgo, como **Ir a Firewall y SSH**, para abrir el lugar donde se corrige. Luego vuelve a ejecutar la revisión.

Los contadores de arriba muestran los problemas **Críticos**, los **Avisos** y las **Notas** que siguen abiertos, y en **Superadas**, cuántas comprobaciones no encontraron nada. Haz clic en **Superadas** al final de la página para ver cada comprobación que no encontró nada que corregir. Las comprobaciones que no se aplican al servidor (no hay Redis, no hay sitios web, no hay Docker…) aparecen en "No se aplican a este servidor".

## ¿Qué comprueba la revisión de seguridad? {#what-is-checked}

| Comprobación | Gravedad | Dónde se corrige |
|---|---|---|
| root puede iniciar sesión por SSH con contraseña | Crítico | **Firewall y SSH** → SSH |
| SSH acepta contraseñas para otras cuentas | Aviso | **Firewall y SSH** → SSH |
| SSH escucha en el puerto 22 | Nota | **Firewall y SSH** → SSH |
| El firewall (ufw) no está instalado o está desactivado | Aviso | **Firewall y SSH** |
| fail2ban no está instalado, no está en ejecución o no vigila SSH (no hay jail `sshd`) | Aviso | **Firewall y SSH** → fail2ban, o **Servicios** |
| El bloqueo por país está activado, pero sus reglas no están cargadas en el kernel | Aviso | **Firewall y SSH** → Bloqueo por país: guarda de nuevo la configuración |
| Una redirección de puertos lleva a una base de datos, una caché o un servicio similar, como MySQL/MariaDB, PostgreSQL, Redis, Memcached, MongoDB, Elasticsearch o PHP-FPM | Aviso | **Firewall y SSH** → Redirección de puertos |
| Se accede al panel sin HTTPS | Crítico | `/etc/nefo/config.json` (consulta más abajo) |
| El panel usa su certificado autofirmado | Nota | **Configuración** |
| Una cuenta del panel no tiene autenticación de dos factores | Crítico | **Cuenta** |
| Hay actualizaciones de seguridad pendientes | Aviso | **Sistema** |
| La búsqueda de actualizaciones tiene más de una semana, o nunca se ejecutó | Nota | **Sistema** |
| Las actualizaciones de seguridad automáticas están desactivadas | Aviso | **Sistema** |
| Hace falta reiniciar para terminar las actualizaciones | Nota | **Configuración** |
| Una cuenta que no es root tiene el ID de usuario 0 | Crítico | **Terminal** |
| Una cuenta tiene la contraseña vacía | Crítico | **Terminal** (`passwd -l <account>`) |
| MariaDB, MySQL, PostgreSQL, Redis, Valkey, Memcached o MongoDB escucha en una dirección que no es 127.0.0.1 | Crítico cuando el firewall deja que cualquiera llegue al puerto; si no, Nota | **Bases de datos** |
| Redis no tiene contraseña | Crítico en una dirección pública que el firewall deja pasar, Aviso en otra dirección pública o cuando dos o más sitios web ejecutan código en este servidor, si no Nota | **Bases de datos** → Redis |
| Memcached está en ejecución mientras dos o más sitios web ejecutan código | Aviso | **Bases de datos** → Memcached |
| Un contenedor de Docker publica puertos en todas las direcciones | Aviso | **Docker** |
| El código de los sitios web puede escuchar en los puertos de otros programas: el [filtro de puertos](#bind-filter) no funciona en este servidor | Aviso | Consulta [más abajo](#bind-filter) |
| Un servicio que ejecuta código de sitios web (PHP-FPM, cron, at, una aplicación) se ejecuta sin el filtro de puertos | Aviso | **Servicios**: reinícialo |
| Un programa en segundo plano creado antes del filtro de puertos aún puede escuchar en cualquier puerto | Nota | **Programas en 2.º plano** |
| Los programas que no se ejecutan como root pueden escuchar en puertos por debajo de 1024 (`net.ipv4.ip_unprivileged_port_start`) | Aviso, o Nota cuando el filtro de puertos mantiene fuera de ellos a los sitios web | **Terminal** (consulta [más abajo](#unprivileged-ports)) |
| Programas almacenados o vistas de una base de datos se ejecutan como otra cuenta, como `root@localhost` ([más](#db-definers)) | Aviso | **Bases de datos** |
| Un sitio web no tiene HTTPS | Aviso | **Sitios web** → (sitio) → **SSL / HTTPS** |
| Un sitio web tiene un certificado, pero no redirige a HTTPS | Nota | **Sitios web** → (sitio) → **SSL / HTTPS** |
| Un certificado caducó | Crítico | **Sitios web** → (sitio) → **SSL / HTTPS** |
| Un certificado caduca en 14 días o menos | Aviso | **Sitios web** → (sitio) → **SSL / HTTPS** |
| Un sitio web sirve archivos que deberían ser privados | Crítico para los secretos, Aviso para las copias y los archivos comprimidos | **Archivos** |
| Un sitio web tiene archivos o carpetas con escritura para todos | Aviso | **Archivos** |
| PHP muestra los errores a los visitantes (`display_errors`) | Aviso | **Software** → PHP → **Administrar** |
| PHP anuncia su versión (`expose_php`) | Nota | **Software** → PHP → **Administrar** |
| Hay actualizaciones pendientes del núcleo, los plugins o los temas de WordPress | Aviso | **Sitios web** → (sitio) → **WordPress** |
| El modo de depuración de WordPress (`WP_DEBUG`) está activado | Aviso | **Sitios web** → (sitio) → **WordPress** |

Algunos detalles:

- **Bases de datos en la red**: la revisión lee en qué direcciones escucha cada programa. Para una dirección pública, mira el firewall: si no hay firewall, o si una regla deja que cualquiera llegue al puerto, es crítico. Un puerto que el firewall solo abre a algunas direcciones (como el **Acceso remoto** de una base de datos), o que no abre en absoluto, es una nota. Una dirección de una red privada (10.x, 172.16–31.x, 192.168.x) es una nota.
- **Cachés compartidas por sitios web**: el código de cada sitio web se ejecuta como su propio usuario de Linux, pero Redis sin contraseña, y Memcached siempre, dejan que cualquier sitio web lea y cambie lo que los demás guardan ahí (opciones de WordPress, sesiones). Cuentan los sitios web PHP y los sitios web de aplicaciones; los sitios estáticos, las redirecciones y los proxies hacia otros servidores no. La solución es Redis con un acceso por sitio web: consulta [Quién puede usar Redis](./databases#redis-access).
- **Docker** escribe sus propias reglas de firewall por delante de las de ufw, así que ufw no bloquea un puerto que publica un contenedor. Publica el puerto en `127.0.0.1` (por ejemplo `127.0.0.1:8080:80`) cuando solo lo usa un sitio web de este servidor.
- **Archivos que sirve un sitio web**: la revisión lista el primer nivel de la carpeta `public` de cada sitio web y le pide al servidor web los archivos que nunca deberían ser públicos: archivos `.env`, carpetas `.git`, `.svn` y `.hg`, `.htpasswd`, volcados de bases de datos (`.sql`, `.sql.gz`, `.dump`, `.sqlite`…), copias de `wp-config.php`, copias de respaldo (`.bak`, `.old`, `.orig`, `.save`, `.swp`, nombres que terminan en `~`), `phpinfo.php` e `info.php`, y archivos comprimidos cuyo nombre parece una copia del sitio (con "backup", "www", "site", "wordpress" o el nombre del dominio). Un hallazgo significa que el servidor web respondió con el archivo. La configuración de Nginx de Nefo oculta los archivos que empiezan por punto, así que en Nginx un archivo `.env` se encuentra, pero no se informa. No se consulta a los sitios web suspendidos, a los que redirigen a otro lugar, a los que piden contraseña ni a las aplicaciones detrás de un proxy.
- **Archivos con escritura para todos**: la revisión recorre la carpeta del sitio web (`/var/www/<domain>`) sin seguir los enlaces simbólicos. Una carpeta con el sticky bit, como una carpeta `tmp` compartida, está bien. Usa 644 para los archivos y 755 para las carpetas.
- **PHP**: la revisión lee los archivos `php.ini` y `conf.d` de cada versión de PHP, y los pools de PHP-FPM, en busca de `display_errors` activado para un sitio web.
- Las actualizaciones de **WordPress** vienen de la última comprobación de la página **WordPress** (o de la pestaña **WordPress** de un sitio web). La revisión de seguridad nunca ejecuta wp-cli por su cuenta. Después de actualizar un sitio, la siguiente comprobación allí indica lo que queda.
- **El panel sin HTTPS**: Nefo activa HTTPS al instalarse. Si está desactivado, define `"enabled": true` en la parte `"tls"` de `/etc/nefo/config.json` y ejecuta `systemctl restart nefo`. No se informa de un panel que solo escucha en 127.0.0.1.

## El código de los sitios web y los puertos de otros programas {#bind-filter}

Cualquier programa de un servidor Linux puede escuchar en un puerto libre desde 1024. Redis, MariaDB, PostgreSQL, Memcached y los sitios web de aplicaciones escuchan en puertos así en 127.0.0.1. Mientras uno de ellos se reinicia, el código de un sitio web (un plugin hackeado, por ejemplo) podría quedarse con su puerto y recibir lo que iba dirigido a ese programa: contraseñas, sesiones, consultas a la base de datos.

Desde la 0.27.0, el filtro de puertos de Nefo mantiene el código de los sitios web fuera de esos puertos. Es un programa diminuto que el kernel ejecuta cuando un proceso pide un puerto:

- PHP-FPM (todas las versiones de PHP, también una que se instale más adelante), cron y at (las tareas cron de los sitios web, y lo que el usuario de un sitio web le pasa a `at`) no pueden escuchar en ningún puerto.
- Un sitio web de aplicación solo puede escuchar en su propio puerto, y un programa en segundo plano en los puertos de su campo **Puertos en los que escucha**.
- Los comandos que Nefo ejecuta como el usuario de un sitio web, como **Ejecutar ahora** de una tarea cron, wp-cli, Composer, npm y los scripts del despliegue con Git, también reciben el filtro.
- root nunca se filtra: el proceso principal de PHP-FPM abre los sockets de los pools como root, las tareas cron de root pueden iniciar servidores, y el panel, su terminal y la propia shell de root funcionan como antes.
- Los clientes no se ven afectados: las conexiones salientes (a una base de datos, a Redis, a una API, el correo), el DNS y el ping funcionan como antes.

Las unidades reciben un drop-in, `/etc/systemd/system/<unit>.d/nefo-bind.conf` (los sitios web de aplicaciones y los programas en segundo plano tienen la línea en su propia unidad), que aplica el filtro cuando la unidad se inicia. Cuando el panel arranca, aplica el filtro a las unidades que ya están en ejecución, sin reiniciarlas. Vuelve a mirar cada hora, por ejemplo por si se instaló `at` con apt. Las tareas cron que se ejecutan [cada pocos segundos](./system#every-few-seconds) corren en un slice propio, `system-panelcron.slice`, al que `panel-cron-filter.service` aplica el filtro una sola vez. Si ese slice funciona sin el filtro, la comprobación lo incluye entre las unidades sin él, y al reiniciar el panel se vuelve a aplicar. El filtro no cuesta nada mientras ningún proceso pide un puerto, y no hay ningún programa en ejecución para él.

**Cuando el filtro no funciona en este servidor**, la revisión muestra un aviso con el motivo:

| Motivo | Qué hacer |
|---|---|
| El filtro de puertos necesita systemd 249 o posterior | Nefo es compatible con systemd 249 y posteriores (Ubuntu 22.04, Debian 12 y posteriores). Actualiza la distribución |
| El filtro de puertos necesita la jerarquía unificada de grupos de control (cgroup v2) | Quita `systemd.unified_cgroup_hierarchy=0` de la línea de comandos del kernel (`GRUB_CMDLINE_LINUX` en `/etc/default/grub`), ejecuta `update-grub` y reinicia el servidor |
| El kernel rechazó el programa del filtro de puertos | Un kernel antiguo, o un contenedor (LXC, OpenVZ, Docker) que no permite programas BPF. Usa una máquina virtual, o consulta a tu proveedor de hosting |
| El filtro de puertos necesita el sistema de archivos BPF en `/sys/fs/bpf`, que no está montado | systemd lo monta al arrancar el servidor, así que normalmente es un contenedor (LXC, OpenVZ, Docker) que no lo tiene. Usa una máquina virtual, o pide a tu proveedor de hosting que lo monte |
| El kernel aceptó el filtro de puertos, pero un programa de prueba aún pudo escuchar en un puerto | Repórtalo con los detalles que muestra el hallazgo |
| Falló la prueba del filtro de puertos que hace el panel | Reinicia el panel con `systemctl restart nefo`. Si el hallazgo sigue apareciendo, repórtalo con sus detalles |

Sin el filtro todo funciona como antes, y Nefo sigue negándose a dar a un sitio web de aplicación o a un programa en segundo plano el puerto de otro, el del panel o el de MariaDB, PostgreSQL, Redis o Memcached.

**Un servicio sin el filtro** se inició antes de recibir el filtro (se instaló fuera del panel, que busca esos servicios cada hora), o no se pudo aplicar el filtro. Reinícialo en la página **Servicios**.

**Un programa en segundo plano creado antes de la 0.27.0** aún puede escuchar en cualquier puerto: Nefo no sabe qué puertos necesita. Mientras se ejecuta, el panel lo revisa cada hora y le aplica el filtro con los puertos en los que escucha en ese momento (un worker de colas no recibe ninguno). O ábrelo en la página **Programas en 2.º plano**, completa **Puertos en los que escucha** y haz clic en **Guardar**.

## Puertos por debajo de 1024 {#unprivileged-ports}

Los puertos por debajo de 1024, como el 80, el 443 y el 25, normalmente son de root. Cuando el ajuste del kernel `net.ipv4.ip_unprivileged_port_start` es menor que 1024, cualquier programa puede escuchar en ellos: mientras el servidor web o el de correo se reinicia, un programa así podría quedarse con el puerto 80 o 443 y recibir las peticiones de los visitantes, o conseguir certificados para tus dominios. El filtro de puertos mantiene el código de los sitios web fuera de esos puertos, así que en ese caso la revisión muestra una nota en lugar de un aviso.

Algunos programas necesitan un valor más bajo, como Docker sin root. Si no es tu caso, vuelve a ponerlo en 1024 en una terminal como root:

```sh
grep -r ip_unprivileged_port_start /etc/sysctl.conf /etc/sysctl.d/
sysctl -w net.ipv4.ip_unprivileged_port_start=1024
```

Luego quita o cambia la línea que encontró el primer comando, para que el ajuste se mantenga después de reiniciar.

## Programas almacenados que se ejecutan como otra cuenta {#db-definers}

MariaDB y MySQL ejecutan un procedimiento almacenado, función, trigger, evento o vista con los privilegios de su definidor, la cuenta de su cláusula `DEFINER`. Un procedimiento, función o vista declarado `SQL SECURITY INVOKER` se ejecuta como quien lo llama, y no se informa. Las importaciones hechas con Nefo 0.24.1 o anterior conservaban el definidor del volcado, a menudo `root@localhost`: el usuario de base de datos del sitio web puede llamar a ese objeto y, a través de él, leer o cambiar cualquier otra base de datos del servidor. Desde la 0.25.0, las importaciones hacen que estos objetos se ejecuten como la cuenta de importación de la base de datos, `nefo-import-<database>`, que solo puede usar su propia base de datos.

La comprobación lista, para cada base de datos, los objetos cuyo definidor no es ni el usuario de la base de datos ni su cuenta de importación. Haz clic en el botón del hallazgo para abrir la lista en la página **Bases de datos** y luego en **Cambiar N objetos**. Nefo:

1. guarda las sentencias originales en `/var/backups/panel/db-server/definers-<date>.sql`, que solo root puede leer;
2. hace que cada objeto se ejecute como `nefo-import-<database>@localhost`, una cuenta bloqueada que solo puede usar esa base de datos, y mantiene el resto como estaba: el cuerpo, el modo SQL, el juego de caracteres, y la programación y el estado de un evento. En MySQL, un procedimiento, función o trigger se elimina y se vuelve a crear; si el servidor rechaza el nuevo, se vuelve a crear el original;
3. vuelve a ejecutar la comprobación de seguridad.

Un objeto que usa otra base de datos deja de funcionar después, igual que tras volver a importar su volcado. Dale lo que necesita dentro de su propia base de datos.

Nefo te deja dos casos a ti. La lista los marca como **A mano**:

- **Triggers que comparten tabla, momento y evento**, como dos triggers `AFTER INSERT` de una misma tabla: volver a crear uno cambiaría el orden en que se ejecutan.
- **Una función no declarada `DETERMINISTIC`, `NO SQL` ni `READS SQL DATA` mientras el registro binario está activo** (MySQL lo mantiene activo por defecto): el servidor se negaría a volver a crearla.

Para cambiarlos tú mismo, abre una terminal como root y arranca el cliente sobre la base de datos: `mariadb shop`, o `mysql shop` con MySQL. Muestra cada sentencia con `SHOW CREATE TRIGGER t_first;` (o `SHOW CREATE FUNCTION lucky;`) y luego elimina los objetos y vuelve a crearlos, en su orden, con el usuario de la base de datos como definidor:

```sql
DROP TRIGGER t_second;
DROP TRIGGER t_first;
CREATE DEFINER=`shop`@`localhost` TRIGGER t_first AFTER INSERT ON items FOR EACH ROW INSERT INTO log (msg) VALUES ('first');
CREATE DEFINER=`shop`@`localhost` TRIGGER t_second AFTER INSERT ON items FOR EACH ROW FOLLOWS t_first INSERT INTO log (msg) VALUES ('second');
```

Para una función así, añade `DETERMINISTIC` o `READS SQL DATA` si eso es cierto para ella. Si no, permítelo solo mientras la vuelves a crear:

```sql
SET GLOBAL log_bin_trust_function_creators = 1;
DROP FUNCTION lucky;
CREATE DEFINER=`shop`@`localhost` FUNCTION lucky() RETURNS INT NOT DETERMINISTIC CONTAINS SQL RETURN FLOOR(RAND() * 100);
SET GLOBAL log_bin_trust_function_creators = 0;
```

## ¿Cuánto tarda? {#limits}

La revisión lee los datos propios del panel y unos pocos archivos, y solo le pide al servidor web de este mismo servidor (127.0.0.1) archivos que existen en la carpeta de un sitio web. Cada comprobación tiene un límite, así que una ejecución sigue siendo breve en un servidor con muchos sitios web:

| Límite | Valor |
|---|---|
| Una ejecución que inicias | 25 segundos como máximo. Las comprobaciones que no terminaron para entonces aparecen como detenidas en su límite, y el resultado indica que es parcial |
| Cada programa al que consulta la revisión (fail2ban, Docker, apt…) | 5 segundos como máximo; un programa que no responde a tiempo se deja fuera |
| Archivos y carpetas recorridos en la carpeta de un sitio web | 20 000 (100 000 para todos los sitios web juntos) |
| Entradas leídas en la carpeta `public` de un sitio web | 5 000 |
| Solicitudes al servidor web de este servidor | 200 en total, 4 a la vez, 3 segundos cada una como máximo |

## Aceptar un hallazgo {#accept-a-finding}

Algunos hallazgos están bien en tu servidor: SSH en el puerto 22 detrás de fail2ban, o un puerto de base de datos que abriste a propósito para una dirección. Haz clic en **Aceptar** en ese hallazgo. Pasa a la pestaña **Aceptados** y deja de contar.

Un hallazgo aceptado vuelve cuando cambian sus datos, por ejemplo cuando otra cuenta recibe el ID de usuario 0, o cuando una base de datos empieza a escuchar en otra dirección. También vuelve si se corrigió y luego aparece de nuevo. Para que vuelva tú mismo, abre la pestaña **Aceptados** y haz clic en **Volver a mostrar**. Aceptar un hallazgo y volver a mostrarlo se anotan en el registro de actividad.

## Revisión diaria y alertas {#daily-check-and-alerts}

Con **Ejecutar todos los días** activado (lo predeterminado), el panel ejecuta la revisión una vez al día en segundo plano, durante su mantenimiento de cada hora, pero nunca en los primeros 10 minutos después de que arranca el panel. Así el panel principal siempre muestra un resultado reciente.

Activa **Avisarme cuando la revisión diaria encuentre un problema nuevo** (desactivado de forma predeterminada) para recibir un mensaje en tus canales de alerta (**Configuración** → **Alertas**) cuando la revisión diaria encuentre un problema crítico o un aviso que la revisión anterior no tenía. Las notas y los hallazgos aceptados nunca se envían. Consulta [Alertas](./mail-alerts#alerts).

## En el panel principal {#on-the-dashboard}

Cuando la última revisión encontró problemas críticos o avisos, **Requiere atención** en el panel principal y la campana muestran "Revisión de seguridad: 3 problemas que corregir" con un botón **Ver**. Cuando no hay ningún problema grave abierto, el mosaico **Riesgos de seguridad** muestra cuándo se ejecutó la revisión por última vez, y al hacer clic en él se abre la revisión de seguridad.

Para recibir avisos de los inicios de sesión en SSH y en el panel, consulta [Alertas de inicio de sesión](./mail-alerts#sign-in-alerts).
