---
title: Bases de datos
description: Instala MariaDB o MySQL, elige una versión de MariaDB, actualiza MariaDB, cambia entre MariaDB y MySQL, crea bases de datos, importa y exporta SQL, comprueba y repara tablas, restaura una base de datos eliminada, permite el acceso remoto, lee el registro de consultas lentas y usa Adminer, phpMyAdmin y el explorador de claves de Redis.
---

# Bases de datos

Nefo ejecuta un servidor de bases de datos compatible con MySQL por servidor: MariaDB (la de tu distribución, o 11.4, 11.8 o 12.3 LTS de MariaDB) o MySQL 8.4 LTS, ajustado para un VPS pequeño y accesible solo desde el propio servidor. La página **Bases de datos** crea bases de datos y usuarios, importa y exporta SQL, abre una base de datos a direcciones elegidas y muestra las consultas lentas. PostgreSQL puede funcionar a su lado.

Esta página trata de:

- elegir MariaDB o MySQL y una versión de MariaDB, instalarlo, cómo lo ajusta Nefo para un servidor pequeño, actualizar MariaDB y cambiar de uno a otro;
- crear bases de datos, mostrar sus datos de acceso y cambiar contraseñas;
- la importación y exportación de SQL;
- comprobar, reparar y optimizar tablas;
- el acceso remoto para una base de datos a la vez;
- el registro de consultas lentas;
- eliminar una base de datos y restaurarla en los días siguientes;
- Adminer y phpMyAdmin, interfaces de bases de datos en tu navegador;
- el explorador de claves de Redis, en la pestaña **Redis** de la misma página, y el estado de Memcached.

PostgreSQL tiene su propia pestaña **PostgreSQL** en esta página y su propia página de documentación: consulta [PostgreSQL](./postgresql). MongoDB, y PostgreSQL como contenedor, están disponibles en la [Tienda de aplicaciones](./apps) como aplicaciones Docker que solo escuchan en 127.0.0.1. Esas aplicaciones Docker no aparecen en la página **Bases de datos**.

## Elegir MariaDB o MySQL {#choose-mariadb-or-mysql}

Un servidor ejecuta un solo servidor de bases de datos compatible con MySQL: MariaDB o MySQL 8.4 LTS. Lo eliges al instalarlo, en la página **Bases de datos**, en la tarjeta **Servidor de bases de datos** de la página **Software** o en la configuración inicial (**Configurar este servidor**). Mientras uno está instalado, el panel se niega a instalar el otro; más adelante puedes [cambiar](#switch-between-mariadb-and-mysql) de uno a otro, con tus bases de datos.

| | MariaDB (recomendado) | MySQL 8.4 LTS |
|---|---|---|
| Procedencia | Los paquetes de tu distribución, o una serie LTS del repositorio propio de MariaDB (consulta [Versiones de MariaDB](#mariadb-versions)) | El repositorio de Oracle, `repo.mysql.com` (la rama `mysql-8.4-lts`) |
| Memoria, aproximadamente | Su buffer pool más unos 100 MB | Su buffer pool más unos 150 MB, o más unos 300 MB con el performance schema activado, que el panel activa a partir de unos 3.5 GB de RAM (es decir, en los servidores de 4 GB) |
| Soporte | Mientras tu distribución le dé soporte; una serie del repositorio de MariaDB, hasta la fecha de fin que MariaDB fija para ella | Oracle da soporte a 8.4 LTS hasta 2032 |
| Sistemas | Todos los sistemas que admite Nefo | Ubuntu 22.04, 24.04 y 26.04 y Debian 12 y 13, solo en amd64 (x86-64) |
| Adecuado para | WordPress y la mayoría de las aplicaciones PHP | Aplicaciones que necesitan MySQL en sí, o un equipo acostumbrado a él |

Ambos funcionan con todo lo de esta página, con las copias de seguridad, las copias de sitios web, el staging de WordPress y las aplicaciones PHP de la tienda de aplicaciones. Adminer y phpMyAdmin abren los dos. En un servidor arm64, o en un sistema para el que Oracle no tiene paquetes, la página **Software** solo ofrece MariaDB e indica el motivo.

## Instalar MariaDB {#install-mariadb}

1. Ve a **Bases de datos**.
2. Selecciona **Instalar MariaDB (recomendado)**. También puedes instalarlo en la página **Software**: deja **MariaDB** seleccionado en la tarjeta **Servidor de bases de datos** y selecciona **Instalar MariaDB**.
3. Espera de uno a dos minutos. El registro de progreso muestra cada paso.

Nefo instala los paquetes `mariadb-server` y `mariadb-client` de tu distribución. Luego escribe sus ajustes, inicia MariaDB y quita los usuarios anónimos y la base de datos `test` que traen algunas versiones.

Para instalar en su lugar una serie más reciente del repositorio propio de MariaDB, consulta [Versiones de MariaDB](#mariadb-versions).

### Cómo se ajusta MariaDB {#how-mariadb-is-tuned}

Nefo escribe sus ajustes en `/etc/mysql/mariadb.conf.d/90-panel.cnf`. El ajuste de memoria más grande, el buffer pool de InnoDB, depende de la RAM del servidor:

| RAM del servidor | `innodb_buffer_pool_size` |
|---|---|
| Menos de 1.5 GB | 128M |
| 1.5 GB o más | 256M |
| 3 GB o más | 512M |
| 7 GB o más | 1G |

Los demás ajustes son iguales en todos los servidores:

| Ajuste | Valor | Por qué |
|---|---|---|
| `bind-address` | `127.0.0.1` | MariaDB solo acepta conexiones desde este servidor |
| `skip-name-resolve` | activado | Sin consulta DNS en cada conexión |
| `performance_schema` | `OFF` | Ahorra memoria |
| `max_connections` | `100` | |
| `character-set-server` | `utf8mb4` | Unicode completo, emoji incluidos |
| `collation-server` | `utf8mb4_unicode_ci` | |

MariaDB usa entonces aproximadamente el tamaño de su buffer pool más 100 MB. La página **Software** muestra esta estimación.

::: warning
No edites `90-panel.cnf`. El panel lo reescribe.
:::

## ¿Qué versiones de MariaDB puedo instalar? {#mariadb-versions}

De forma predeterminada, MariaDB viene de tu distribución. Así, sus correcciones de seguridad llegan con las actualizaciones del sistema y no se agrega ningún otro repositorio. En su lugar, puedes instalar una serie de soporte a largo plazo (LTS) del repositorio propio de MariaDB, `dlm.mariadb.com`, cuando necesites una MariaDB más reciente que la de tu distribución:

| Serie | MariaDB le da soporte hasta | Se ofrece en |
|---|---|---|
| 11.4 LTS | 29 de mayo de 2029 | Ubuntu 22.04 y 24.04, Debian 12 |
| 11.8 LTS | 4 de junio de 2028 | Ubuntu 22.04 y 24.04, Debian 12 |
| 12.3 LTS | 12 de junio de 2029 | Ubuntu 22.04, 24.04 y 26.04, Debian 12 y 13 |

Una serie solo se ofrece donde es más reciente que la MariaDB propia de la distribución:

| Sistema | MariaDB de la distribución | Series que se ofrecen |
|---|---|---|
| Ubuntu 22.04 | 10.6 | 11.4, 11.8, 12.3 |
| Ubuntu 24.04 | 10.11 | 11.4, 11.8, 12.3 |
| Debian 12 | 10.11 | 11.4, 11.8, 12.3 |
| Ubuntu 26.04 | 11.8 | 12.3 |
| Debian 13 | 11.8 | 12.3 |

MariaDB 12.3 no instala Galera (el software de clúster de MariaDB, que un servidor único no usa); 11.4 y 11.8 lo traen porque sus paquetes lo exigen.

Para instalar una serie:

1. Ve a **Software**. En la tarjeta **Servidor de bases de datos**, deja **MariaDB** seleccionado.
2. Debajo, elige la versión, como **11.4 LTS de MariaDB**. La versión de tu distribución, como "10.11, la de la distribución", sigue siendo la predeterminada.
3. Selecciona **Instalar MariaDB 11.4**.

La configuración inicial (**Configurar este servidor**) ofrece las mismas versiones en **MariaDB**, y también `nefo setup --db mariadb-11.4` (consulta [Línea de comandos](./cli#nefo-setup)).

Lo que hace el panel con una serie del repositorio de MariaDB:

- Descarga la clave de firma de MariaDB de `https://supplychain.mariadb.com/MariaDB-Server-GPG-KEY` (o de `keyserver.ubuntu.com`) y solo la acepta si su huella es exactamente `177F 4010 FE56 CA33 3630 0305 F165 6F24 C74C D1D8`, la "MariaDB Signing Key" que figura en la documentación de MariaDB. La guarda como `/etc/apt/keyrings/panel-mariadb.gpg`, de confianza solo para este repositorio.
- Escribe `/etc/apt/sources.list.d/panel-mariadb.list` con una sola línea, solo para esa serie, como `https://dlm.mariadb.com/repo/mariadb-server/11.4/repo/ubuntu noble main`. Tu servidor recibe entonces las versiones menores de 11.4 con las actualizaciones del sistema, nunca una serie más reciente por sí sola.
- Comprueba que apt va a instalar realmente los paquetes de MariaDB de esa serie y luego instala `mariadb-server` y `mariadb-client`, ajustados como la MariaDB de la distribución.

Desinstalar MariaDB también quita el archivo del repositorio y la clave.

El panel se niega:

- a instalar una serie mientras hay otra MariaDB instalada: usa **Actualizar** en su lugar (ver más abajo);
- a instalar una MariaDB más antigua que aquella cuyos datos están en `/var/lib/mysql`, conservados de una instalación anterior, porque no podría leerlos. Instala esa versión o una más reciente, o mueve antes el directorio de datos a otro lugar.

## Actualizar MariaDB {#upgrade-mariadb}

Puedes actualizar la MariaDB instalada a una serie LTS más reciente del repositorio de MariaDB, como la 10.11 de la distribución a 11.4, o la 11.8 de Debian 13 a 12.3, sin mover tus bases de datos.

1. Ve a **Software**. En la tarjeta **Servidor de bases de datos**, selecciona **Actualizar**.
2. Elige la serie. El cuadro de diálogo muestra lo que va a ocurrir y cuánto espacio libre en disco necesita.
3. Selecciona **Actualizar a MariaDB 11.4** y sigue el registro.

La actualización sigue este orden:

1. Se exporta cada base de datos, en un archivo SQL comprimido con gzip por base de datos, a una carpeta nueva de `/var/backups/panel/db-server/`. El panel conserva estos volcados hasta que los eliminas.
2. Se descargan los paquetes de la serie nueva y se conservan los de la instalada, para que la vuelta atrás funcione sin red.
3. MariaDB pasa a solo lectura, el panel cuenta las filas de cada tabla y MariaDB se detiene. Su directorio de datos se copia en `/var/lib/mysql.before-11.4-<date>-<time>` y `/etc/mysql`, en la carpeta de los volcados. A partir de aquí, los sitios web no pueden usar sus bases de datos hasta que termine la actualización, normalmente unos minutos.
4. Los paquetes nuevos reemplazan a los antiguos e inician MariaDB sobre los mismos datos, todavía en solo lectura. Luego `mariadb-upgrade` actualiza sus tablas del sistema.
5. El panel comprueba que MariaDB informa la versión nueva, que cada base de datos tiene las mismas tablas con el mismo número de filas, vistas, rutinas, triggers y eventos, y que cada usuario de base de datos del panel puede iniciar sesión con su contraseña.
6. MariaDB vuelve a aceptar escrituras y se elimina la copia del directorio de datos.

Si falla cualquier paso a partir del 4, el panel vuelve a poner la MariaDB anterior: quita los paquetes nuevos, restaura `/etc/mysql` y el directorio de datos copiado, vuelve a instalar los paquetes antiguos e inicia MariaDB. El registro termina con el motivo. Tus bases de datos quedan entonces como estaban antes de la actualización.

::: warning No se puede volver a una serie anterior
Después de una actualización, MariaDB ya actualizó sus archivos de datos y sus tablas del sistema, que una MariaDB más antigua no puede leer. El panel rechaza volver a una versión anterior, como de 11.8 a 11.4, e indica el motivo. Para volver atrás, exporta las bases de datos, desinstala MariaDB con sus datos, instala la versión más antigua e impórtalas.
:::

El panel necesita espacio libre en disco para los volcados, la copia del directorio de datos y los paquetes: aproximadamente una vez y media el directorio de datos más 400 MB. Sin ese espacio, se niega a empezar. También se niega mientras MariaDB está detenida, o cuando la configuración del servidor mueve el directorio de datos fuera de `/var/lib/mysql`.

## Instalar MySQL {#install-mysql}

1. Ve a **Bases de datos** y selecciona **Instalar MySQL 8.4 en su lugar**. En la página **Software**, elige **MySQL 8.4 LTS** en la tarjeta **Servidor de bases de datos** y selecciona **Instalar MySQL 8.4 LTS**.
2. Espera de dos a cuatro minutos. El registro de progreso muestra cada paso.

Nefo agrega por sí mismo el repositorio de Oracle, en lugar de instalar el paquete `mysql-apt-config` de Oracle:

- Descarga la clave de firma de `https://repo.mysql.com/RPM-GPG-KEY-mysql-2025` y solo la acepta si su huella es exactamente `BCA4 3417 C3B4 85DD 128E C6D4 B7B3 B788 A8D3 785C`, la clave de MySQL Release Engineering que figura en la documentación de MySQL. Guarda la clave como `/etc/apt/keyrings/panel-mysql.gpg`.
- `/etc/apt/sources.list.d/panel-mysql.list` confía en esa clave solo para este repositorio, y solo incluye la rama `mysql-8.4-lts`.
- Oracle renueva la clave de vez en cuando; la copia actual caduca el 23 de octubre de 2027. Una vez por semana, el panel busca una copia renovada de la misma clave y reemplaza la anterior, para que `apt-get update` siga funcionando.

Después instala `mysql-community-server` y `mysql-community-client` sin preguntas. La cuenta `root` de MySQL no tiene contraseña: inicia sesión solo a través del socket local (`auth_socket`), como root en el servidor, y el panel no guarda ninguna contraseña de root. Por último, el panel quita cualquier usuario anónimo y la base de datos `test`.

### Cómo se ajusta MySQL {#how-mysql-is-tuned}

Nefo escribe `/etc/mysql/mysql.conf.d/90-panel.cnf` antes de que el paquete inicie MySQL por primera vez, así que MySQL nunca se ejecuta con los valores predeterminados de Oracle en tu servidor. Los ajustes de memoria dependen de la RAM del servidor:

| RAM del servidor | `innodb_buffer_pool_size` | `max_connections` | `table_open_cache` | `temptable_max_ram` |
|---|---|---|---|---|
| Menos de 1.5 GB | 128M | 75 | 400 | 32M |
| 1.5 GB o más | 256M | 100 | 600 | 64M |
| 3 GB o más | 512M | 150 | 1000 | 128M |
| 7 GB o más | 1024M | 200 | 2000 | 256M |

Los demás ajustes:

| Ajuste | Valor | Por qué |
|---|---|---|
| `bind-address` | `127.0.0.1` | MySQL solo acepta conexiones desde este servidor, hasta que una base de datos permita el acceso remoto |
| `mysqlx` | `OFF` | Sin receptor del X Protocol en el puerto 33060: PHP y el panel usan el protocolo clásico |
| `disable_log_bin` | activado | Sin registros binarios que llenen el disco: el servidor no tiene réplicas |
| `performance_schema` | `OFF` por debajo de unos 3.5 GB de RAM, `ON` a partir de ahí (es decir, en los servidores de 4 GB) | Ocupa de 100 a 200 MB por sí solo |
| `skip-name-resolve`, `host_cache_size` | activado, `0` | Sin consulta DNS en cada conexión |
| `innodb_log_buffer_size` | `16M` | El valor predeterminado de MySQL 8.4 es 64M |
| `character-set-server`, `collation-server` | `utf8mb4`, `utf8mb4_unicode_ci` | Lo mismo que MariaDB, para que los volcados pasen de uno a otro |

MySQL usa entonces aproximadamente el tamaño de su buffer pool más 150 MB, o más 300 MB con el performance schema activado. La página **Software** muestra esta estimación; la página **Servicios** muestra lo que usa realmente.

Los usuarios inician sesión con `caching_sha2_password`, el método predeterminado de MySQL 8.4, que admiten `mysqli` y PDO de PHP. `mysql_native_password` sigue desactivado, tal como lo trae MySQL 8.4: calcula el hash con SHA-1 sin sal, y MySQL 9 lo eliminó. Por eso, un hash de contraseña antiguo de otro servidor, como los que guarda cPanel, no se puede reutilizar en MySQL: una base de datos traída de otro lugar necesita su contraseña, o una nueva.

En MySQL, el panel ejecuta el SQL con el comando `mysql` en lugar de `mariadb`, exporta con `mysqldump`, y el servicio se llama `mysql`.

::: warning
No edites `90-panel.cnf`. El panel lo reescribe.
:::

## ¿Puedo cambiar entre MariaDB y MySQL? {#switch-between-mariadb-and-mysql}

Sí, a partir de v0.24.0. Un servidor ejecuta un solo servidor de bases de datos, pero puedes reemplazar MariaDB por MySQL 8.4 LTS, o MySQL por MariaDB, con tus bases de datos, sus usuarios y sus privilegios.

1. Ve a **Software**. En la tarjeta **Servidor de bases de datos**, en **MySQL 8.4 LTS en su lugar** (o **MariaDB en su lugar**), selecciona **Cambiar a MySQL 8.4 LTS** (o **Cambiar a MariaDB**).
2. Lee el cuadro de diálogo. Enumera las bases de datos y las cuentas que pasan al otro servidor, y cómo inicia sesión cada cuenta después.
3. Escribe `mysql` (o `mariadb`) para confirmar y selecciona el botón del cambio.

Volver a MariaDB instala la MariaDB de tu distribución. Si no hay ninguna base de datos, la misma tarea solo reemplaza un servidor por el otro.

### Qué hace el cambio {#what-the-switch-does}

1. El panel descarga los paquetes del servidor nuevo y conserva los del antiguo para poder volver atrás. Todavía no cambia nada para tus sitios web.
2. El servidor antiguo pasa a solo lectura: los sitios web aún pueden leer sus bases de datos, pero no escribir. El panel lee sus cuentas y privilegios, cuenta las filas de cada tabla y exporta cada base de datos a una carpeta nueva de `/var/backups/panel/db-server/`.
3. El servidor antiguo se detiene. Su directorio de datos se mueve a `/var/lib/mysql.mariadb-<date>-<time>` (o `.mysql-…`) y `/etc/mysql` se copia en la carpeta de los volcados. Sus paquetes se quitan. A partir de aquí, los sitios web no pueden usar sus bases de datos hasta que termine el cambio.
4. El servidor nuevo se instala como lo instala la página **Software**, y queda en solo lectura. El acceso remoto y el registro de consultas lentas se vuelven a configurar como estaban.
5. Se crean las cuentas, se importa cada base de datos y se vuelven a conceder los privilegios. Los volcados de MySQL 8 se adaptan a MariaDB como los adapta la importación de sitios web: sus intercalaciones `utf8mb4_0900_*` pasan a ser las de MariaDB (`utf8mb4_unicode_520_ci`, la intercalación propia de un idioma o `utf8mb4_bin`) y se omiten los ajustes exclusivos de MySQL. Los volcados de MariaDB 11 que van a MySQL reciben las intercalaciones de MySQL en lugar de las `uca1400` de MariaDB (`utf8mb4_uca1400_ai_ci` pasa a ser `utf8mb4_0900_ai_ci`).
6. El panel comprueba que cada base de datos tiene las mismas tablas con el mismo número de filas, vistas, rutinas, triggers y eventos, y que cada usuario de base de datos del panel inicia sesión con su contraseña. Luego el servidor vuelve a aceptar escrituras y se elimina el directorio de datos antiguo.

Si falla cualquier paso a partir del 3, el panel quita el servidor nuevo, restaura la configuración y el directorio de datos del antiguo, vuelve a instalar sus paquetes y lo inicia: vuelves a estar donde estabas. Los volcados se conservan en ambos casos.

Cuánto tarda depende del tamaño de tus bases de datos: la exportación, la importación y el recuento de filas leen cada uno todos los datos una vez.

### Cuentas y contraseñas {#accounts-and-passwords}

MariaDB y MySQL guardan las contraseñas de forma distinta, así que no todas las contraseñas pueden pasar al otro servidor:

| Cuenta | Después del cambio |
|---|---|
| El usuario de una base de datos de la página **Bases de datos** | Su contraseña, que el panel conoce, en `localhost` y en cada dirección permitida para el acceso remoto |
| Una cuenta que creaste tú con una contraseña `mysql_native_password`, que va a MariaDB | Su contraseña, a partir de su hash |
| Una cuenta que inicia sesión a través del socket (`unix_socket` en MariaDB, `auth_socket` en MySQL) | Vuelve a iniciar sesión a través del socket |
| Cualquier otra cuenta que creaste tú, como una cuenta de MariaDB que va a MySQL (MySQL 8.4 mantiene desactivado `mysql_native_password`) o una cuenta de MySQL que va a MariaDB (MariaDB no puede leer `caching_sha2_password`) | Se crea con una contraseña aleatoria nueva y bloqueada. El registro enumera cada una. Define una contraseña como root en el servidor: `ALTER USER 'name'@'localhost' IDENTIFIED BY '…' ACCOUNT UNLOCK;` |

Sus privilegios se vuelven a conceder a partir del `SHOW GRANTS` del servidor antiguo. Un privilegio que el otro servidor no tiene se omite y se indica en el registro, igual que las concesiones de roles y de proxy, que el panel no traslada.

### Qué sigue funcionando {#what-keeps-working}

- Los sitios web conservan sus ajustes: se conectan a `localhost`, a través del mismo socket en ambos servidores.
- phpMyAdmin y Adminer abren el servidor nuevo.
- Copias de seguridad: las nuevas usan el programa de exportación del servidor nuevo, y una copia de seguridad hecha antes del cambio se puede restaurar después.
- El acceso remoto sigue abierto para las mismas direcciones.

### Cuándo se niega el panel {#when-the-panel-refuses}

El cuadro de diálogo enumera lo que hay que corregir antes, en **Corrige esto primero:**, y el botón del cambio queda desactivado:

| Motivo | Qué hacer |
|---|---|
| El panel no conoce la contraseña del usuario de una base de datos (una base de datos traída de otro lugar solo con el hash de su contraseña) | Define una contraseña nueva para esa base de datos en la página **Bases de datos** y ponla en los ajustes del sitio web |
| Hacia MySQL: tablas que usan uno de los motores de almacenamiento propios de MariaDB (Aria y otros), secuencias o tablas versionadas por el sistema | Conviértelas, por ejemplo con `ALTER TABLE … ENGINE=InnoDB`, o elimínalas |
| Hacia MySQL: columnas `INET4`, `INET6` o `UUID` | Cámbialas, por ejemplo a `VARCHAR` |
| Hacia MySQL: vistas, triggers o rutinas cuyo definer tiene un nombre de usuario de más de 32 caracteres | Vuelve a crearlos con otro definer |
| Un nombre de base de datos que empieza con un guion | Cambia el nombre de la base de datos |
| No hay suficiente espacio libre en disco: los volcados y los datos importados junto al directorio de datos antiguo necesitan aproximadamente el doble del tamaño de tus bases de datos más 700 MB | Libera espacio; elimina volcados antiguos |

El cambio también se rechaza mientras el servidor está detenido, cuando la configuración del servidor mueve el directorio de datos fuera de `/var/lib/mysql` y, en el caso de MySQL, donde MySQL no se ofrece (arm64, o un sistema para el que Oracle no tiene paquetes).

Algunas diferencias solo aparecen al importar los datos, como un índice que MariaDB marca como `IGNORED` y que MySQL no conoce. La importación falla entonces y el panel vuelve al servidor antiguo, con el error en el registro.

## Volcados de las actualizaciones y los cambios {#dumps-from-upgrades-and-switches}

La tarjeta **Servidor de bases de datos** de la página **Software** enumera las carpetas en **Volcados conservados**: cuándo, qué (como "MariaDB 10.11.14 → MariaDB 11.4"), si terminó como **Hecho**, **Revertido** o **Falló**, cuántas bases de datos, su tamaño y la carpeta. Cada base de datos es un archivo, `001.sql.gz`, `002.sql.gz` y así sucesivamente, con `manifest.json`, que indica la base de datos de cada archivo, porque los nombres de bases de datos pueden contener caracteres que un nombre de archivo no admite. Solo root puede leer la carpeta.

Para recuperar una base de datos, descomprime su archivo e impórtalo en la página **Bases de datos**. Para eliminar una carpeta, selecciona **Eliminar estos volcados** (la papelera que está a su lado). El panel se niega mientras haya una actualización o un cambio en curso.

## Crear una base de datos {#create-a-database}

1. Ve a **Bases de datos** y selecciona **Agregar base de datos**.
2. Escribe un nombre en **Base de datos**. Se crea un usuario con el mismo nombre, y ese usuario solo puede usar esta base de datos.
3. Deja **Contraseña** vacío para obtener una contraseña aleatoria segura, o escribe la tuya.
4. Opcional: elige un sitio en **Sitio web**. Una copia de seguridad de ese sitio web incluye entonces esta base de datos.
5. Selecciona **Crear base de datos**.

Una tarjeta titulada **Datos de conexión de** seguido del nombre de la base de datos muestra entonces **Base de datos**, **Usuario**, **Contraseña** y **Host**. El host siempre es `localhost`.

Las reglas para los nombres y las contraseñas:

- Los nombres empiezan con una letra y solo usan `a-z`, `0-9` y `_`, con 32 caracteres como máximo. Estos nombres están reservados: `mysql`, `information_schema`, `performance_schema`, `sys`, `test`, `root`, `mariadb`, `phpmyadmin`, `debian_sys_maint`. El panel también rechaza un nombre que ya usa una base de datos o un usuario de base de datos en MariaDB.
- Las contraseñas tienen de 12 a 64 caracteres, formados por letras, dígitos y `! # % * + , . : = ? @ ^ _ ~ -`. Una contraseña generada tiene 24 caracteres.

Las bases de datos nuevas usan `utf8mb4` y `utf8mb4_unicode_ci`.

### Usuarios y privilegios {#users-and-privileges}

Cada base de datos tiene un usuario, `name@localhost`, con todos los privilegios sobre esa base de datos y ninguno sobre las demás. Con el acceso remoto activado, ese usuario también recibe una copia para cada dirección permitida (consulta [Permitir el acceso remoto](#allow-remote-access)). Aparte del usuario temporal que ejecuta las importaciones (consulta [Importar](#import)), el panel no crea usuarios adicionales ni cambia privilegios. Si lo necesitas, usa el comando `mariadb` (`mysql` en MySQL) en el servidor como root.

La lista muestra las bases de datos que creó el panel. Una base de datos que se quitó fuera del panel se marca como **No se encontró en MariaDB** (o **No se encontró en MySQL**).

## Mostrar los datos de acceso de una base de datos {#show-a-database-s-login}

Selecciona **Mostrar acceso** en la fila de la base de datos. La tarjeta de datos de conexión muestra el nombre, el usuario, la contraseña y el host, cada uno con un botón para copiar. Si Adminer o phpMyAdmin están instalados, la tarjeta también tiene **Abrir en Adminer** o **Abrir en phpMyAdmin**.

## Cambiar la contraseña de una base de datos {#change-a-database-password}

1. Abre el menú de la base de datos y selecciona **Contraseña nueva**.
2. Deja **Generar una contraseña aleatoria segura**, o elige **Usar mi propia contraseña** y escríbela. Tu propia contraseña sigue las mismas reglas que al [crear una base de datos](#create-a-database).
3. Selecciona **Contraseña nueva**.

El panel define la contraseña nueva y la muestra en la tarjeta de datos de conexión. Si la base de datos está vinculada a un sitio web WordPress que creó el panel, el panel también escribe la contraseña nueva en el `wp-config.php` de ese sitio. Las demás aplicaciones dejan de conectarse hasta que actualices sus ajustes.

Si la base de datos permite el acceso remoto, los usuarios remotos también reciben la contraseña nueva.

## Exportar e importar {#export-and-import}

### Exportar {#export}

Abre el menú de la base de datos y selecciona **Exportar (.sql)**. Tu navegador descarga un archivo SQL simple con un nombre como `shop_20261126-143000.sql`.

El volcado se hace con `mariadb-dump --single-transaction` (`mysqldump` en MySQL, también con `--set-gtid-purged=OFF`), así que el sitio web sigue funcionando durante la exportación. Incluye las rutinas almacenadas y los triggers.

### Importar {#import}

1. Abre el menú de la base de datos y selecciona **Importar**.
2. Elige un archivo en **Archivo SQL (.sql o .sql.gz)**. Un archivo `.sql.gz` se descomprime sobre la marcha.
3. Opcional: marca **Vaciar primero la base de datos (eliminar todas sus tablas)**. La base de datos se elimina y se vuelve a crear antes de la importación, y su usuario conserva el acceso.
4. Selecciona **Importar**.

Una importación puede ocupar hasta 4 GB.

Un volcado hecho por el otro servidor, como una copia de seguridad de antes de un [cambio](#switch-between-mariadb-and-mysql), también se importa: el panel reescribe, mientras el archivo va entrando, los nombres de intercalación que este servidor no conoce (las `utf8mb4_0900_*` de MySQL 8 en MariaDB, las `uca1400` de MariaDB 11 en MySQL). En MySQL también quita `NO_AUTO_CREATE_USER`, que MariaDB escribe en el modo SQL de cada trigger y rutina y que MySQL 8 rechaza. Aparte de eso y de los definers (ver más abajo), nada más cambia en el archivo; un volcado que usa otra base de datos se sigue rechazando. Restaurar una copia de seguridad de base de datos funciona de la misma forma.

La importación se ejecuta como un usuario temporal de MariaDB, `nefo-import-` seguido del nombre de la base de datos, con todos los privilegios sobre esta base de datos y ninguno sobre las demás ni sobre el servidor. Los triggers, las vistas, las rutinas almacenadas y los eventos del archivo reciben a este usuario como definer: mientras el archivo va entrando, el panel cambia cada cláusula `DEFINER` del archivo, como `DEFINER=root@localhost`, por `DEFINER=CURRENT_USER`, así que se ejecutan solo con los privilegios sobre esta base de datos, sin importar quién los creó en el servidor anterior. El texto de los datos, como una fila que contiene `DEFINER=`, queda igual. El panel elimina este usuario cuando termina la importación, también cuando falla. Cuando el archivo creó triggers, vistas, rutinas o eventos, que se ejecutan como este usuario, el panel lo conserva: bloqueado, para que nadie pueda iniciar sesión con él, y con privilegios solo sobre esta base de datos. Eliminar la base de datos también lo elimina. El usuario propio de la base de datos puede seguir usando, cambiando y eliminando estos objetos; pero en MySQL y en MariaDB anterior a 11.3 solo ve el código de las rutinas almacenadas que creó él mismo.

En MySQL, los nombres de usuario se cortan a los 32 caracteres, así que con un nombre de base de datos largo el nombre del usuario se acorta y se le agrega un hash corto. La primera línea de los volcados de las versiones más recientes de MariaDB, `/*M!999999\- enable the sandbox mode */`, que rechazan el cliente de MySQL y los clientes antiguos de MariaDB, se omite.

El archivo solo puede contener SQL. Los comandos propios del cliente, como `\!` (ejecutar un comando de shell), `\.` o `source` (leer otro archivo) y `\T` o `tee` (escribir un archivo), y `LOAD DATA LOCAL INFILE` (copiar un archivo de este servidor a una tabla) se rechazan: la importación se detiene en esa línea (el mensaje dice cuál) y lo que el archivo hizo antes se queda en la base de datos. Las líneas `DELIMITER`, que usan los volcados con rutinas almacenadas y triggers, funcionan como antes. Los archivos hechos con `mysqldump`, `mariadb-dump`, phpMyAdmin o Adminer no contienen nada de esto.

::: warning
Si el archivo usa otra base de datos, por ejemplo con `USE other_db`, `CREATE DATABASE other_db` o `INSERT INTO other_db.posts`, MariaDB rechaza esa sentencia y la importación se detiene con un mensaje que empieza por "El archivo SQL usa otra base de datos, other_db." Lo que el archivo hizo antes de esa línea se queda en la base de datos. Quita del archivo las líneas `CREATE DATABASE` y `USE`, o vuelve a exportar la base de datos sin `--databases`, y luego impórtala de nuevo con **Vaciar primero la base de datos (eliminar todas sus tablas)** marcada. Las líneas `CREATE DATABASE` y `USE` que nombran esta misma base de datos no son un problema.
:::

## Comprobar y reparar tablas {#tables-and-repair}

Abre el menú de la base de datos y selecciona **Tablas y reparación**. La ventana enumera las tablas de la base de datos con su **Motor**, **Filas**, **Datos**, **Índices** y espacio **Sin usar** (el espacio que las filas eliminadas dejaron en la tabla). El número de filas de las tablas InnoDB es una estimación.

Marca tablas para trabajar con ellas, o no marques ninguna para trabajar con todas, y luego selecciona:

| Botón | Qué hace |
|---|---|
| **Comprobar** | Busca tablas dañadas (`CHECK TABLE`) |
| **Reparar** | Repara las tablas MyISAM y Aria (`REPAIR TABLE`) |
| **Optimizar** | Reconstruye las tablas para devolver el espacio de las filas eliminadas (`OPTIMIZE TABLE`) |
| **Analizar** | Actualiza las estadísticas que usa el servidor para planificar las consultas (`ANALYZE TABLE`) |
| **Convertir a InnoDB** | Copia las tablas MyISAM y Aria en tablas InnoDB (`ALTER TABLE … ENGINE=InnoDB`) |

Cada uno se ejecuta como una tarea. Su registro muestra lo que dijo el servidor sobre cada tabla y termina con un recuento, como "Done in 3s: 12 OK, 0 with notes, 0 with warnings, 1 with errors".

El panel ejecuta `mariadb-check` (`mysqlcheck` en MySQL) como el usuario propio de la base de datos, que solo puede acceder a esta base de datos. Su contraseña va a un archivo temporal que solo root puede leer, nunca a la línea de comandos. Si el panel no conoce la contraseña de ese usuario, dale primero una nueva con **Contraseña nueva**.

Las tablas InnoDB se reparan solas cuando MariaDB arranca, así que **Reparar** informa que no lo admiten. Una tabla InnoDB dañada necesita una restauración desde una copia de seguridad.

::: warning
**Optimizar** y **Convertir a InnoDB** reconstruyen cada tabla, y la tabla queda bloqueada mientras tanto: puede que el sitio web tenga que esperar. Ejecútalos cuando el sitio web tenga poco tráfico. **Optimizar** necesita un espacio libre en disco de aproximadamente el tamaño de la tabla más grande, más 100 MB; una conversión necesita aproximadamente el doble del tamaño de las tablas. El panel se niega cuando el disco tiene menos. Haz una copia de seguridad antes de una conversión: InnoDB resiste mejor las caídas y bloquea filas en lugar de tablas enteras, pero ocupa más espacio en disco.
:::

## Permitir el acceso remoto {#allow-remote-access}

De forma predeterminada, MariaDB solo acepta conexiones desde el propio servidor. Puedes permitir que direcciones elegidas se conecten a una base de datos, por ejemplo una herramienta de informes en la computadora de tu oficina.

Antes de empezar, instala y activa el firewall ufw en la página **Firewall y SSH**. El panel rechaza el acceso remoto mientras ufw no esté instalado.

1. Abre el menú de la base de datos y selecciona **Acceso remoto**.
2. En **Direcciones permitidas**, escribe una dirección. Selecciona **Agregar una dirección** para agregar más.
3. Selecciona **Guardar**.

Conéctate con el usuario y la contraseña de la base de datos a la dirección IP pública del servidor, puerto 3306.

### Direcciones permitidas {#allowed-addresses}

- Direcciones IPv4 o IPv6 individuales, como `203.0.113.10` o `2001:db8::1`.
- Rangos IPv4 en notación CIDR, como `198.51.100.0/24`, no más amplios que `/16`.
- No es posible usar rangos IPv6, porque MariaDB no puede compararlos. Escribe direcciones IPv6 individuales.
- Como máximo 10 direcciones por base de datos.
- Se rechazan las direcciones de loopback, `0.0.0.0` y las de multidifusión.

### Qué cambia el panel {#what-the-panel-changes}

| Dónde | Cambio |
|---|---|
| Usuarios de MariaDB | Para cada dirección, un usuario `name@address` con la misma contraseña y los mismos privilegios que el usuario local |
| Firewall (ufw) | Para cada dirección, una regla que permite el puerto 3306/tcp solo desde esa dirección, con el comentario `MariaDB name` |
| Ajustes de MariaDB | `/etc/mysql/mariadb.conf.d/99-panel-remote.cnf` hace que MariaDB escuche en todas las interfaces (`0.0.0.0`, o `::` cuando se permite una dirección IPv6). El archivo solo existe mientras al menos una base de datos permita el acceso remoto |

MySQL funciona de la misma forma: el archivo es `/etc/mysql/mysql.conf.d/99-panel-remote.cnf`, el comentario de las reglas es `MySQL name`, y un usuario remoto se elimina y se vuelve a crear cuando cambia, porque MySQL no tiene `CREATE OR REPLACE USER`. En ese caso, los mensajes de abajo dicen MySQL.

MariaDB se reinicia la primera vez que se activa el acceso remoto, y de nuevo cuando se desactiva para la última base de datos. Los sitios web pierden su base de datos durante unos segundos. Si en ese momento hay otra tarea en curso, el cuadro de diálogo dice "MariaDB tiene que reiniciarse antes de aceptar conexiones remotas." Selecciona **Reiniciar MariaDB** cuando la tarea haya terminado.

Si MariaDB no se inicia con el archivo de acceso remoto, el panel quita el archivo e inicia MariaDB sin él, para que tus sitios web sigan funcionando.

::: warning
- Si el firewall está desactivado, el puerto 3306 está abierto para todos. MariaDB sigue aceptando solo las direcciones de la lista.
- Las conexiones no van cifradas salvo que el cliente pida TLS. Para datos sensibles, usa un túnel SSH o una VPN.
- Incluye solo direcciones que controles y que no cambien.
:::

Para desactivar el acceso remoto, vuelve a abrir **Acceso remoto** y selecciona **Desactivar**. Eliminar una base de datos también quita sus usuarios remotos y sus reglas de firewall.

## Encontrar consultas lentas {#find-slow-queries}

MariaDB puede anotar en un registro cada consulta que tarda más de un umbral. Esto te ayuda a encontrar lo que hace lento un sitio web.

1. Ve a **Bases de datos** → **Consultas lentas**. La pestaña aparece cuando MariaDB está instalado.
2. Define **Más lentas que** en un número de segundos, de 0.1 a 60.
3. Activa el interruptor **Registrar consultas lentas** y selecciona **Aplicar**.

MariaDB debe estar en ejecución para cambiar estos ajustes. El cambio se aplica de inmediato, a las conexiones abiertas después de él, y se mantiene tras un reinicio: el panel lo guarda en `/etc/mysql/mariadb.conf.d/99-panel-slowlog.cnf`, y el registro se escribe en `/var/log/mysql/mariadb-slow.log`. En MySQL, los ajustes están en `/etc/mysql/mysql.conf.d/99-panel-slowlog.cnf` y el registro es `/var/log/mysql/mysql-slow.log`.

El panel rota el registro para que no pueda llenar el disco, en MariaDB y en MySQL. Una vez por hora lo revisa y, cuando el registro pasa de 50 MB o su entrada más antigua tiene 7 días, el panel le cambia el nombre, hace que el servidor abra uno nuevo (`FLUSH SLOW LOGS`, sin reiniciar) y comprime el antiguo a su lado, como `mariadb-slow.log-YYYYMMDD-HHMMSS.gz` (`mysql-slow.log-…` en MySQL). Conserva los 4 más recientes y elimina los más antiguos. La pestaña muestra cuántos conserva en ese momento. La tabla solo lee el registro actual.

La tabla muestra las 200 entradas más recientes, de la más nueva a la más antigua, leídas de los últimos 4 MB del registro:

| Columna | Significado |
|---|---|
| **Hora** | Cuándo se ejecutó la consulta |
| **Usuario y host** | Quién la ejecutó, como `shop@localhost` |
| **Base de datos** | La base de datos que usó |
| **Duración** | Cuánto tardó, en segundos |
| **Filas examinadas** | Cuántas filas leyó MariaDB |
| **Consulta** | La consulta. Selecciónala para verla completa, hasta 2000 caracteres. Las consultas más largas se marcan como **Acortada** |

Selecciona **Actualizar** para volver a leer el registro, y **Vaciar registro** para vaciarlo. **Vaciar registro** solo vacía el registro actual; los registros antiguos comprimidos se conservan hasta que la rotación los elimina.

::: tip
El registro agrega un poco de trabajo al servidor. Desactiva el interruptor y selecciona **Aplicar** cuando termines.
:::

## Adminer {#adminer}

Adminer te permite explorar y editar tus bases de datos en el navegador, como phpMyAdmin.

### Instalar Adminer {#install-adminer}

1. Instala primero un servidor web, en la página **Software**. Adminer se ejecuta en él con PHP.
2. Ve a **Software** → **Adminer (interfaz de bases de datos)** y selecciona **Instalar**.

El panel descarga Adminer 6.3.1 (la compilación con todos los controladores de Adminer) y lo comprueba con una suma de verificación SHA-256 fijada antes de instalarlo. Abre bases de datos MariaDB o MySQL, y bases de datos PostgreSQL cuando PostgreSQL está instalado (consulta [PostgreSQL en Adminer](./postgresql#postgresql-in-adminer)). Su controlador de SQLite rechaza todos los inicios de sesión, porque SQLite no tiene contraseña.

### Abrir Adminer {#open-adminer}

1. Selecciona **Abrir en Adminer** en la parte superior de la página **Bases de datos**, o en la tarjeta de datos de conexión de una base de datos. **Software** → **Abrir Adminer** hace lo mismo.
2. Adminer se abre en una pestaña nueva, en el puerto de las herramientas de bases de datos, por ejemplo `https://203.0.113.10:28444/dbtools/adminer/` (consulta [El puerto de las herramientas de bases de datos](#tools-port)).
3. Inicia sesión en Adminer con el usuario y la contraseña de la base de datos que muestra **Mostrar acceso**.

### Cómo se protege Adminer {#how-adminer-is-protected}

Solo se puede llegar a Adminer a través del inicio de sesión del panel:

- Se ejecuta en un sitio interno de tu servidor web al que solo se llega desde este servidor, en una dirección que los demás usuarios del servidor no pueden ocupar: un socket en `/run/nefo-dbtools`, una carpeta que solo root puede abrir (Nginx), `127.0.0.2` en el puerto 80 (Apache) o un puerto entre 225 y 241 en `127.0.0.1` (OpenLiteSpeed). phpMyAdmin tiene la suya: `127.0.0.3` con Apache.
- El panel solo se conecta si es el propio servidor web el que escucha en esa dirección, así que el token nunca llega a otro programa.
- Ese sitio interno solo responde a las solicitudes que llevan un token secreto. Las demás solicitudes reciben `404`.
- El panel solo agrega el token a las solicitudes de una pestaña que abrió para ti, mientras dure tu sesión del panel. Las demás solicitudes reciben `401` y nunca llegan a Adminer.
- Las cookies del panel nunca se envían a Adminer, y un script en una de las páginas de Adminer no puede usar el panel.

Así, no se puede llegar a Adminer desde internet, y otros programas del servidor no pueden usarlo sin el token.

Adminer puede importar archivos de hasta 256 MB, y una solicitud puede ejecutarse durante un máximo de 600 segundos. Para volcados más grandes, usa **Importar** en la página **Bases de datos**.

Desinstalar Adminer quita sus archivos y su sitio interno. Tus bases de datos no se tocan. Desinstalar el servidor web también quita Adminer.

## phpMyAdmin {#phpmyadmin}

phpMyAdmin es la otra interfaz de bases de datos, para MariaDB y MySQL. Instala la que prefieras, o ambas: no comparten archivos.

### Instalar phpMyAdmin {#install-phpmyadmin}

1. Instala primero un servidor web, en la página **Software**. phpMyAdmin se ejecuta en él con PHP.
2. Ve a **Software** → **phpMyAdmin (interfaz de bases de datos)** y selecciona **Instalar**.

El panel descarga phpMyAdmin 5.2.3 (todos los idiomas) desde `files.phpmyadmin.net` y lo comprueba con una suma de verificación SHA-256 fijada antes de descomprimirlo en `/usr/share/nefo-phpmyadmin`. Deja fuera el script de configuración, los ejemplos y la documentación local (los enlaces de ayuda abren en cambio docs.phpmyadmin.net). phpMyAdmin guarda sus archivos temporales en `/var/lib/nefo-phpmyadmin/tmp`.

El panel escribe el `config.inc.php` de phpMyAdmin, con una clave aleatoria de cifrado de cookies:

- Inicias sesión con el usuario y la contraseña de una base de datos, solo en el servidor de bases de datos de este servidor. No puedes elegir otro servidor, iniciar sesión sin contraseña ni iniciar sesión como `root`.
- phpMyAdmin no busca versiones nuevas ni envía informes de errores.
- Su formulario de cambio de contraseña está oculto. Cambia la contraseña de una base de datos en la página **Bases de datos**, que también actualiza el `wp-config.php` de un sitio web WordPress.

### Abrir phpMyAdmin {#open-phpmyadmin}

1. Selecciona **Abrir en phpMyAdmin** en la parte superior de la página **Bases de datos**, en el menú de una base de datos o en la tarjeta de datos de conexión. **Software** → **Abrir phpMyAdmin** hace lo mismo.
2. phpMyAdmin se abre en una pestaña nueva, en el puerto de las herramientas de bases de datos, por ejemplo `https://203.0.113.10:28444/dbtools/phpmyadmin/`.
3. Inicia sesión con el usuario y la contraseña de la base de datos que muestra **Mostrar acceso**.

phpMyAdmin está protegido como Adminer (consulta [Cómo se protege Adminer](#how-adminer-is-protected)), en su propio sitio interno con su propio token secreto. Fuera de una pestaña abierta por el panel, responde `401`, y una clave de API tampoco puede llegar a él. Solo los tres puntos de entrada de phpMyAdmin se ejecutan como PHP, y solo sus scripts, estilos e imágenes se sirven como archivos; todo lo demás responde `404`, incluido el script de configuración. phpMyAdmin envía su propia Content-Security-Policy y comprueba sus propios tokens de formulario.

Como Adminer, phpMyAdmin puede importar archivos de hasta 256 MB, y una solicitud puede ejecutarse durante un máximo de 600 segundos. Desinstalar phpMyAdmin quita sus archivos, su sitio interno y sus ajustes. Tus bases de datos no se tocan. Desinstalar el servidor web también quita phpMyAdmin.

## El puerto de las herramientas de bases de datos {#tools-port}

Adminer y phpMyAdmin se abren en un puerto propio: el puerto de las herramientas de bases de datos, por defecto el puerto del panel + 1 (un puerto libre al azar si ese está ocupado). **Configuración** lo muestra junto al puerto del panel, como **phpMyAdmin, Adminer: puerto 28444**, y `nefo info` lo muestra también. Un panel actualizado desde 0.25.0 o anterior lo elige en su primer arranque.

Para tu navegador, ese puerto es un sitio distinto del panel. Un script en una página de las herramientas, sea por un fallo de la herramienta o por un valor malicioso en la base de datos de un sitio web, no puede usar el panel en tu nombre, y las cookies del panel nunca se envían a las herramientas. El puerto solo sirve las dos herramientas, con el certificado del panel:

- El panel abre la herramienta con un ticket que sirve una sola vez, en 30 segundos. La pestaña nueva lo cambia por una cookie propia, que solo sirve mientras dure tu sesión del panel: cuando cierras la sesión del panel, la pestaña deja de funcionar.
- Una clave de API no puede abrir las herramientas.
- Las direcciones antiguas en el puerto del panel, `<path>/phpmyadmin/` y `<path>/adminer/`, llevan a la página **Bases de datos**.

### Abre el puerto en tu firewall {#tools-port-firewall}

- ufw en el servidor: el panel deja entrar al puerto de las herramientas de bases de datos a quien deja entrar al puerto del panel, con reglas marcadas `Nefo DB tools`, y las mantiene al día cuando cambias las reglas del puerto del panel (consulta [Firewall (ufw)](./security#firewall-ufw)).
- firewalld: el instalador abre los dos puertos. Después de actualizar desde 0.25.0, abre tú el nuevo, por ejemplo `firewall-cmd --permanent --add-port=28444/tcp` y `firewall-cmd --reload`.
- El firewall en la nube de tu proveedor (grupo de seguridad): permite el puerto de las herramientas de bases de datos como el del panel.

Si tu navegador no llega al puerto, el panel te lo dice en lugar de abrir la herramienta: **Tu navegador no llega al puerto 28444**, con lo que hay que abrir. Con un certificado autofirmado, tu navegador también puede avisar sobre el certificado en ese puerto: abre una vez la dirección que muestra el panel y acéptalo.

## Explorador de claves de Redis {#redis-key-browser}

Cuando Redis está instalado, la página **Bases de datos** tiene una pestaña **Redis**. Para instalar Redis, ve a **Software** → **Redis** → **Instalar**. Consulta [Software](./software#redis) para ver cómo se configura.

La pestaña muestra la versión de Redis, cuánto tiempo lleva en ejecución, **Memoria usada** (con el límite de memoria) y el número de **Claves**. Si dice **Redis está instalado pero no está en ejecución.**, inicia Redis en la página **Servicios**.

### Quién puede usar Redis {#redis-access}

El Redis que instala el panel pide contraseña. La parte de arriba de la pestaña **Redis** muestra quién puede usarlo:

- **Contraseña compartida**: para el software que configuras a mano. Llega a todas las claves de todas las bases de datos, pero a ninguno de los comandos de administración (`CONFIG`, `MODULE`, `DEBUG`, `REPLICAOF`, `SHUTDOWN`, `ACL`, `MONITOR`…). Selecciona **Mostrar** para verla.
- El acceso propio de cada sitio web: un usuario de Redis con el nombre del usuario de Linux del sitio web, con su propia contraseña, su propia base de datos (de 1 a 15) y un prefijo de claves (`<user>:`). Solo puede leer y cambiar las claves que empiezan por su prefijo, y no tiene comandos de administración, publicación/suscripción ni funciones. Hasta 15 sitios web pueden tener uno.
- La cuenta propia del panel, que solo usa el panel, por el socket Unix de Redis `/run/redis/redis-server.sock` (solo root y Redis). El panel nunca envía una contraseña por TCP a lo que escuche en el puerto 6379.

Los usuarios están en `/etc/redis/users.acl`, que el panel escribe entero: Redis solo guarda un SHA-256 de cada contraseña. No lo edites a mano.

### Dar a un sitio web su propio acceso {#give-a-website-its-own-access}

1. Selecciona **Dar a un sitio web su propio acceso**, elige el sitio web y selecciona **Crear el acceso**.
2. La tarjeta **Acceso a Redis de …** muestra el **Servidor**, el **Nombre de usuario**, la **Contraseña**, la **Base de datos** y el **Prefijo de claves**. Más tarde, **Configuración** en la fila del acceso lo muestra de nuevo.
3. Para WordPress con el plugin Redis Object Cache, pon las líneas que muestra la tarjeta en `wp-config.php`, encima de `/* That's all, stop editing! */`, en lugar de las líneas `WP_REDIS_` que ya haya. Después activa la caché de objetos en WordPress, en Ajustes → Redis. `WP_REDIS_GRACEFUL` mantiene el sitio web en marcha, sin caché, cuando no puede conectarse a Redis (detenido, o el acceso quitado): sin esa línea, el plugin muestra “Error establishing a Redis connection” en lugar de las páginas.

```php
define( 'WP_REDIS_HOST', '127.0.0.1' );
define( 'WP_REDIS_PORT', 6379 );
define( 'WP_REDIS_PASSWORD', [ 'example_com', 'the password' ] );
define( 'WP_REDIS_DATABASE', 1 );
define( 'WP_REDIS_PREFIX', 'example_com:' );
define( 'WP_REDIS_SELECTIVE_FLUSH', true );
define( 'WP_REDIS_GRACEFUL', true );
```

Las demás aplicaciones inician sesión con el nombre de usuario y la contraseña (`AUTH user password`), seleccionan la base de datos del acceso y empiezan cada clave con el prefijo: Redis rechaza las demás claves. En Laravel, configura `REDIS_USERNAME` y `REDIS_PASSWORD`, `REDIS_DB` y `REDIS_CACHE_DB` con la base de datos del acceso, y `REDIS_PREFIX` con su prefijo de claves.

**Quitar** en el menú del acceso elimina el usuario de Redis y vacía su base de datos: quita también las líneas `WP_REDIS_` del `wp-config.php` del sitio web. Eliminar el sitio web también quita su acceso.

La cuenta de un sitio web empieza en la base de datos 0 hasta que selecciona la suya. Ahí puede listar nombres de claves y vaciar la base de datos, aunque no leer sus valores: no guardes nada privado en la base de datos 0, y da su propio acceso a cada sitio web que use Redis.

### Proteger un Redis anterior {#secure-redis}

El Redis que instaló una versión anterior del panel no tiene contraseña, y el panel no lo cambia por su cuenta: los sitios web que lo usan ya no podrían conectarse. La pestaña dice **Redis no tiene contraseña**, o **Una sola contraseña para todos los sitios web** cuando configuraste `requirepass` tú mismo, y la [revisión de seguridad](./security-check) avisa mientras dos o más sitios web ejecutan código en el servidor.

1. Selecciona **Proteger Redis…** (o **Dar a los sitios web su propio acceso…**), lee lo que cambia y selecciona **Proteger Redis**.
2. El panel conserva el `requirepass` que configuraste, así que los sitios web que lo usan siguen funcionando; si no, crea una contraseña compartida nueva. Escribe el archivo de usuarios, añade una línea `aclfile` y el socket Unix en un bloque al final de `/etc/redis/redis.conf`, convierte `requirepass` y cualquier línea `user default` en comentarios, y reinicia Redis. Si Redis no arranca, se restauran los archivos anteriores.
3. Los sitios web que usaban Redis sin contraseña ya no pueden conectarse hasta que les des a cada uno su propio acceso y pegues sus líneas, o pongas la contraseña compartida en su configuración. Mientras tanto WordPress con el plugin Redis Object Cache muestra “Error establishing a Redis connection” en lugar de sus páginas, salvo que su `wp-config.php` tenga `define( 'WP_REDIS_GRACEFUL', true );`: añade esa línea antes de proteger Redis y WordPress sigue funcionando sin caché, algo más lento. Otras aplicaciones pueden mostrar errores.

Si `redis.conf` define usuarios propios, o un `aclfile` en otro lugar, el panel no toca los usuarios de Redis y lo indica en la pestaña.

### Buscar claves {#find-keys}

1. Elige una base de datos de 0 a 15. La lista muestra cuántas claves tiene cada una.
2. Escribe un patrón. `*` coincide con cualquier cosa y `?` con un carácter, por ejemplo `user:*`.
3. Selecciona **Buscar**.

La búsqueda recorre las claves en pasos de unas 100. Si hay más, selecciona **Seguir buscando**.

### Ver una clave {#view-a-key}

Selecciona una clave para ver su **Tipo**, **Caduca en** y **Tamaño**, y su valor:

| Tipo | Qué muestra el panel |
|---|---|
| string | Los primeros 64 KB del valor |
| list, hash, set, sorted set | Los primeros 200 elementos. Cada elemento se corta a los 4 KB |
| stream y otros tipos | Solo el tipo y la caducidad |

Los caracteres que no se pueden mostrar en los valores binarios se reemplazan.

### Eliminar claves {#delete-keys}

- Para eliminar una clave, selecciónala y luego **Eliminar clave**.
- Para eliminar todas las claves de la base de datos elegida, selecciona **Vaciar la base de datos 0** (el botón muestra el número de la base de datos), escribe el número para confirmar y selecciona **Eliminar todas las claves**.

Los sitios web que usan Redis como caché la reconstruyen. Los datos guardados solo en Redis se pierden.

El explorador no edita valores ni tiempos de caducidad. Para eso, usa `redis-cli` en el servidor.

El explorador inicia sesión con la cuenta propia del panel, por el socket Unix. En un Redis que el panel no gestiona, inicia sesión con el `requirepass` de `/etc/redis/redis.conf`: por el socket Unix de Redis cuando lo tiene; si no, por TCP, después de comprobar que el programa del puerto 6379 se ejecuta como Redis o root.

## Eliminar una base de datos {#delete-a-database}

1. Abre el menú de la base de datos y selecciona **Eliminar**.
2. Escribe el nombre de la base de datos para confirmar y selecciona **Eliminar**.

Esto elimina la base de datos, todas sus tablas y su usuario. Con ella se van sus usuarios remotos, sus reglas de firewall y sus programaciones de copias de seguridad automáticas. Las copias de seguridad ya hechas se conservan en la página **Copias de seguridad**.

Antes de eliminar nada, Nefo exporta la base de datos a `/var/backups/panel/db-deleted/`, una carpeta que solo root puede leer, y conserva esa copia durante 7 días. La eliminación se ejecuta como una tarea; su registro dice hasta cuándo se conserva la copia. Si la exportación falla, la base de datos no se elimina.

Cuando eliminas un sitio web, sus bases de datos se conservan salvo que marques **Eliminar también sus bases de datos**: se quedan aquí, sin vínculo con ningún sitio web. Restaurar la copia de seguridad del sitio web las vuelve a vincular. Con **Eliminar también sus bases de datos** marcada, las bases de datos del sitio web también van a **Bases de datos eliminadas** (consulta [Eliminar un sitio web](./websites#delete-a-website)).

### Bases de datos eliminadas {#deleted-databases}

La lista **Bases de datos eliminadas**, debajo de las bases de datos, muestra cada copia con su tamaño, cuándo se eliminó la base de datos y en cuántos días se quita la copia.

- **Restaurar** vuelve a crear la base de datos y su usuario con los datos que tenían cuando se eliminó, como una tarea. El usuario recupera su contraseña anterior, y la base de datos su sitio web, si el sitio web todavía existe. El acceso remoto no se vuelve a activar: vuelve a permitir las direcciones en **Acceso remoto**. Si el panel no conocía la contraseña anterior, el usuario recibe una nueva: consúltala con **Mostrar acceso** y ponla en los ajustes del sitio web.
- **Eliminar ya** elimina la copia. Después ya no se puede restaurar.
- **Guardar durante** define cuántos días se conservan las copias, de 1 a 90. Selecciona **Guardar**. Las copias más antiguas se eliminan en menos de una hora.

La restauración se rechaza mientras exista una base de datos o un usuario con el mismo nombre ("Ya existe una base de datos o un usuario llamado shop. Elimínalo o cámbiale el nombre y luego restaura."), o cuando el disco tiene menos espacio libre del que necesita la base de datos.

La restauración da al usuario todos los privilegios sobre su propia base de datos, como cuando se creó. Los demás privilegios que tenía el usuario, como los que tenía sobre otras bases de datos, no se le devuelven: el registro de la tarea los enumera.

### Cuando no se puede hacer una copia {#when-no-copy-can-be-made}

El panel necesita espacio para la copia: un espacio libre en disco de aproximadamente el tamaño de la base de datos, más 100 MB. Lo comprueba antes de eliminar nada. Si el disco está demasiado lleno, o MariaDB no está en ejecución, el panel se niega con un mensaje como "No hay suficiente espacio libre en el disco para guardar antes una copia de la base de datos (necesario, libre: 1250 MB, 800 MB)". Libera espacio, o marca **Eliminar sin guardar una copia** y vuelve a seleccionar **Eliminar**.

::: danger
**Eliminar sin guardar una copia** elimina la base de datos de inmediato, y no se puede deshacer.
:::

Desde la API: `DELETE /api/databases/{id}` con `{"confirm": "shop"}` responde 202 con la tarea; agrega `"skip_copy": true` para eliminarla de inmediato sin copia (200). `GET /api/db/deleted` enumera las copias, `POST /api/db/deleted/{id}/restore` restaura una y `DELETE /api/db/deleted/{id}` la elimina.

## Desinstalar MariaDB {#uninstall-mariadb}

Desinstala MariaDB en la página **Software**. El panel se niega mientras MariaDB contenga alguna base de datos que no sea una de sus propias bases de datos del sistema, incluidas las bases de datos creadas fuera del panel. Consulta [Software](./software) para saber qué conserva una desinstalación.

Una MariaDB del repositorio de MariaDB se va con su archivo de repositorio y su clave.

MySQL se desinstala de la misma forma, en su tarjeta, con la misma comprobación. El panel también quita el repositorio de Oracle y su clave. El directorio de datos `/var/lib/mysql` se conserva salvo que marques la casilla y escribas `mysql`.

Para reemplazar uno por otro conservando tus bases de datos, mejor [cámbialo](#switch-between-mariadb-and-mysql).

## PostgreSQL {#postgresql}

PostgreSQL funciona junto a MariaDB o MySQL, en su propia pestaña **PostgreSQL** de esta página: la versión de tu distribución o de la 15 a la 19 del proyecto PostgreSQL, con bases de datos y propietarios, importación y exportación, acceso remoto por TLS, copias de seguridad y actualizaciones de versión mayor. Consulta [PostgreSQL](./postgresql).

## Memcached {#memcached}

Cuando Memcached está instalado (**Software** → **Memcached**), la página **Bases de datos** tiene una pestaña **Memcached**. Muestra la versión, cuánto tiempo lleva en ejecución, **Memoria usada** con el límite, el número de **Elementos**, la tasa de aciertos y las conexiones abiertas. También muestra lo que informa el propio Memcached: que solo escucha en 127.0.0.1 y que UDP está desactivado.

**Reiniciar** vacía la caché. Consulta [Software](./software#memcached) para ver cómo se configura.

Memcached no tiene contraseñas: cada sitio web del servidor puede leer y cambiar lo que los demás guardan en él, como sesiones u opciones de WordPress en caché. La [revisión de seguridad](./security-check) avisa cuando Memcached está en ejecución y dos o más sitios web ejecutan código. Para varios sitios web, usa Redis con un [acceso para cada sitio web](#redis-access), y deja Memcached para un solo sitio web.
