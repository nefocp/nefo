---
title: Docker
description: Ejecuta contenedores y proyectos de Compose, abre una terminal en un contenedor, administra imágenes, redes y volúmenes, descarga imágenes privadas y pon un contenedor en un sitio web detrás de un proxy inverso.
---

# Docker

Nefo instala Docker de tu distribución y administra los contenedores, los proyectos de Compose, las imágenes, las redes y los volúmenes en la página **Docker**, con una terminal en cada contenedor, y descarga imágenes privadas con las credenciales que guardes. Publica los puertos de los contenedores solo en 127.0.0.1, así que llegas a ellos a través de un sitio web, y rechaza los proyectos de Compose que debilitarían el servidor, como los contenedores privilegiados o los puertos abiertos a internet.

Esta página trata de cada pestaña, de las comprobaciones de seguridad que ejecuta el panel sobre los proyectos de Compose, de cómo encajan las aplicaciones Docker de la tienda de aplicaciones y de cómo hacer público un contenedor a través de un sitio web.

## Instalar Docker {#install-docker}

Ve a **Software** → **Docker** y selecciona **Instalar**. El panel instala `docker.io` de tu distribución, con su plugin Compose cuando hay uno disponible. El elemento de menú **Docker** aparece cuando Docker está instalado.

Si más adelante falta el plugin Compose, el panel lo instala la primera vez que inicias un proyecto de Compose.

Debian 12 no trae Compose v2. Allí el panel toma el plugin Compose, y solo ese paquete, del repositorio de Docker (`download.docker.com`). Comprueba la clave de firma del repositorio con la que lleva Nefo y fija apt para que Docker en sí (`docker.io`) siga viniendo de Debian, con las actualizaciones de seguridad de Debian. El plugin se actualiza con tus demás paquetes. Al desinstalar Docker también se quita el repositorio. La pestaña **Compose** muestra la versión del plugin y de dónde viene.

En Debian 13, el comando `docker` viene en un paquete propio, `docker-cli`, y Compose v2 es el paquete `docker-compose` de Debian. El panel instala los dos junto con Docker, desde Debian.

Para desinstalar Docker, consulta [Software](./software#when-an-uninstall-is-refused). Se rechaza mientras existan contenedores, proyectos de Compose o aplicaciones Docker.

## ¿Por qué los puertos se quedan en 127.0.0.1? {#why-ports-stay-on-127-0-0-1}

Los puertos que publica Docker se saltan el firewall ufw: un contenedor publicado en todas las direcciones queda abierto a internet, diga lo que diga ufw. Por eso, el panel:

- publica los contenedores que inicia solo en `127.0.0.1`;
- rechaza los proyectos de Compose que publican un puerto en cualquier otra dirección.

Para hacer público un contenedor, pon un sitio web delante de él. Consulta [Poner un contenedor en un sitio web](#put-a-container-on-a-website).

## Contenedores {#containers}

La pestaña **Contenedores** enumera todos los contenedores del servidor, en ejecución o no, con su imagen, su estado, sus puertos y sus redes. Aquí también aparecen los contenedores de los proyectos de Compose y de las aplicaciones de la tienda de aplicaciones.

La fila de cada contenedor tiene un botón **Iniciar** o **Detener**, y las demás acciones están en su menú:

| Acción | Qué hace |
|---|---|
| **Iniciar** / **Detener** | Inicia o detiene el contenedor |
| **Terminal** | Abre una shell dentro del contenedor. Solo para contenedores en ejecución |
| **Reiniciar** | Reinicia el contenedor |
| **Registros** | Muestra las últimas 200 líneas de su salida, con marcas de tiempo |
| **Eliminar** | Quita el contenedor, incluso mientras se ejecuta |

::: warning
**Eliminar** pierde los datos del contenedor, salvo que estén guardados en un volumen.
:::

### Ejecutar un contenedor {#run-a-container}

1. En la pestaña **Contenedores**, selecciona **Ejecutar un contenedor**.
2. Completa:
   - **Imagen**, como `nginx:alpine`;
   - **Nombre del contenedor**, como `my-app`;
   - **Puerto en este servidor** (de 1024 a 65535) y **Puerto en el contenedor**, si el contenedor sirve algo;
   - **Variables de entorno (una NAME=value por línea)**, como `TZ=UTC`.
3. Selecciona **Iniciar**.

El panel descarga la imagen si hace falta e inicia el contenedor con la política de reinicio `unless-stopped`, así que vuelve después de un reinicio. El puerto se publica solo en `127.0.0.1`.

### Terminal en un contenedor {#terminal-in-a-container}

Selecciona **Terminal** para abrir una shell dentro de un contenedor en ejecución. El panel usa `bash` cuando la imagen lo tiene, y `sh` en caso contrario. La sesión termina cuando cierras la ventana o tras 30 minutos sin actividad.

## Proyectos de Compose {#compose-projects}

Un proyecto de Compose es un `compose.yaml` que ejecuta varios contenedores juntos. El panel guarda cada proyecto en `/var/lib/panel-compose/<name>/compose.yaml`, que solo puede leer root, y lo ejecuta como el proyecto de Compose `panel-<name>`.

### Crear un proyecto {#create-a-project}

1. Ve a **Docker** → **Compose** y selecciona **Proyecto nuevo**.
2. Escribe un **Nombre del proyecto**: letras minúsculas, dígitos y guiones, hasta 40 caracteres. Los contenedores se llaman `panel-<name>-<service>-1`.
3. Escribe el archivo en el campo `compose.yaml`. **Insertar ejemplo** completa un pequeño ejemplo que funciona.
4. Selecciona **Crear e iniciar**.

El panel comprueba el archivo, lo guarda e inicia los contenedores, descargando las imágenes que necesita. Las rutas relativas del archivo, como `./data:/data`, se refieren a la carpeta del proyecto.

Un proyecto mínimo:

```yaml
services:
  web:
    image: traefik/whoami
    restart: unless-stopped
    ports:
      - "127.0.0.1:8081:80"
```

`compose.yaml` puede ocupar hasta 64 KB.

### Editar un proyecto {#edit-a-project}

Abre el menú de un proyecto y selecciona **Editar**. Cambia el archivo y selecciona **Guardar y aplicar**. El panel comprueba el archivo nuevo, lo guarda y vuelve a crear los contenedores cuya configuración cambió. También se quitan los contenedores de los servicios que quitaste del archivo.

### Acciones de un proyecto {#project-actions}

| Acción | Qué hace |
|---|---|
| **Iniciar** | Comprueba el archivo e inicia los contenedores |
| **Detener** | Detiene los contenedores |
| **Reiniciar** | Reinicia los contenedores |
| **Actualizar imágenes** | Comprueba el archivo, descarga imágenes más recientes y vuelve a crear los contenedores |
| **Quitar contenedores** | Detiene y quita los contenedores. Los volúmenes y `compose.yaml` se conservan |
| **Registros** | Las últimas 200 líneas de cada contenedor |
| **Eliminar** | Quita los contenedores, las redes y la carpeta del proyecto con `compose.yaml`. Marca **Eliminar también sus volúmenes (se pierden los datos que contienen)** para eliminar también los volúmenes. Las imágenes se conservan |

### Comprobaciones de seguridad {#safety-checks}

Antes de guardar un proyecto, y antes de cada inicio y actualización, el panel le pide a Compose la configuración final, con los include, extends y variables resueltos. Rechaza un proyecto que debilitaría el servidor:

| Se rechaza | Por qué |
|---|---|
| `privileged: true` | Un contenedor privilegiado tiene control total del servidor |
| `network_mode`, `pid`, `ipc`, `userns_mode` o `cgroup` definidos como `host`, o una red llamada `host` o con el driver `host` | El contenedor compartiría el propio espacio de nombres del servidor |
| `network_mode`, `pid` o `ipc` definidos como `container:<name>` para un contenedor de fuera del proyecto | El contenedor compartiría la red o los procesos de otro contenedor. Para un servicio del mismo proyecto, usa `service:<name>` |
| Cualquier `cap_add` | Privilegios adicionales para el contenedor |
| Cualquier `devices` o `device_cgroup_rules` | Dispositivos del host entregados a un contenedor |
| `security_opt` distinto de `no-new-privileges` | Opciones como `seccomp=unconfined` o `apparmor=unconfined` debilitan el aislamiento del contenedor |
| Cualquier `sysctls` | Ajustes del kernel |
| Un puerto sin `127.0.0.1` o `::1` como dirección del host, como `"8080:80"`, o un puerto sin número publicado | Docker escucharía en todas las direcciones, saltándose el firewall |
| Un montaje bind de `/etc`, `/root`, `/boot`, `/proc`, `/sys`, `/dev`, o de cualquier cosa dentro de ellos | Las carpetas del sistema le dan a un contenedor el control del servidor |
| Un montaje bind del socket de Docker, `/var/run/docker.sock` o `/run/docker.sock`, o de una carpeta que lo contenga, como `/`, `/var`, `/var/run` o `/run` | El socket le da a un contenedor el control de Docker, y por tanto del servidor |
| Un volumen con nombre cuya opción `device` sea una de esas rutas, y los secrets o configs leídos desde una de esas rutas | Las mismas carpetas, montadas de otra forma |

Las rutas se comprueban tal como están escritas y después de seguir los enlaces simbólicos. `/etc/localtime` y `/etc/timezone` se pueden montar en solo lectura (`:ro`), para que un contenedor pueda usar la zona horaria del servidor.

Cuando una comprobación falla, el editor muestra qué servicio y qué ajuste se rechazaron. No se guarda ni se inicia nada.

## Imágenes {#images}

La pestaña **Imágenes** enumera las imágenes locales con su tamaño, su fecha de creación y los contenedores que las usan (**Usada por**).

- **Descargar imagen** descarga una imagen, como `nginx:alpine` o `ghcr.io/acme/api:1.4`, o su versión más reciente si su etiqueta ha cambiado, en una tarea con registro. En un registro guardado en la pestaña **Registros**, el panel inicia sesión con sus credenciales (consulta [Registros privados](#private-registries)).
- **Quitar** elimina una imagen. Si hay contenedores que la usan, el panel los nombra y vuelve a preguntar antes de quitar la imagen de todos modos.
- **Quitar las que no se usan** elimina todas las imágenes que ningún contenedor usa. Se vuelven a descargar cuando hacen falta.

Las imágenes también se descargan cuando ejecutas un contenedor, inicias un proyecto de Compose o seleccionas **Actualizar imágenes**.

## Redes {#networks}

Los contenedores de una misma red se encuentran entre sí por su nombre: en una red con dos contenedores llamados `api` y `db`, `api` se conecta a `db` en la dirección `db`.

La pestaña **Redes** enumera las redes de Docker: las propias de Docker (`bridge`, `host` y `none`), las de los proyectos de Compose y de las aplicaciones de la tienda de aplicaciones, y las tuyas. Cada una muestra su driver, su subred y su puerta de enlace, si es **Interna**, el proyecto de Compose o la aplicación a la que pertenece, y los contenedores conectados, en marcha o detenidos, con su dirección y sus alias. La columna **Redes** de la pestaña **Contenedores** muestra las redes de cada contenedor.

### Crear una red {#create-a-network}

1. Ve a **Docker** → **Redes** y selecciona **Nueva red**.
2. Escribe un **Nombre de la red**: de 2 a 64 letras, números, puntos, guiones o guiones bajos. `bridge`, `host`, `none` y los nombres que empiezan por `panel-` o `panelapp-` quedan reservados para Docker y para los proyectos y aplicaciones del panel.
3. Opcional: escribe una **Subred (opcional)** de `/8` a `/29`, como `172.30.0.0/24`, y una **Puerta de enlace (opcional)** dentro de ella. Si dejas la subred vacía, Docker elige una libre; si dejas vacía la puerta de enlace, es la primera dirección de la subred.
4. Opcional: marca **Interna: sus contenedores se encuentran entre sí, pero no salen a internet**.
5. Selecciona **Crear**.

El panel rechaza una subred que se solape con otra red de Docker o con una de las direcciones del propio servidor, y los rangos `0.0.0.0/8`, `127.0.0.0/8`, `169.254.0.0/16` y de `224.0.0.0` en adelante.

El panel solo crea redes bridge, con direcciones IPv4. Las redes overlay, macvlan e ipvlan necesitan un swarm o módulos del kernel que un único servidor no necesita.

### Conectar un contenedor {#connect-a-container}

En la fila de una red, selecciona **Conectar un contenedor**, elige el **Contenedor** y, si quieres, un **Alias (opcional)**: otro nombre con el que lo encuentran los demás contenedores de la red. El contenedor entra en la red al momento, aunque esté en marcha, y conserva sus otras redes. La **×** junto a un contenedor de la red lo desconecta.

Los contenedores de un proyecto de Compose vuelven a tener las redes de su `compose.yaml` cada vez que Compose los recrea (**Guardar y aplicar**, **Actualizar imágenes**): para que el contenedor de un proyecto siga en una red, declara esa red en su `compose.yaml` como red externa.

### Eliminar una red {#delete-a-network}

**Eliminar** quita una red que no usa ningún contenedor, en marcha o detenido: desconéctalos primero. Las redes propias de Docker no se pueden eliminar, y las de los proyectos de Compose y las aplicaciones se quitan junto con su proyecto o aplicación.

## Volúmenes {#volumes}

Un volumen guarda los datos de un contenedor fuera del contenedor, así que se conservan cuando el contenedor se quita o se recrea.

La pestaña **Volúmenes** enumera los volúmenes de Docker con los contenedores que los usan, en marcha o detenidos, y el proyecto de Compose o la aplicación a la que pertenecen. Un volumen que Docker creó para un contenedor sin darle nombre aparece como **Anónimo**.

### Crear un volumen {#create-a-volume}

Selecciona **Nuevo volumen**, escribe un **Nombre del volumen** (de 2 a 64 letras, números, puntos, guiones o guiones bajos) y selecciona **Crear**. El volumen usa el driver `local` de Docker: sus datos están en `/var/lib/docker/volumes/<name>/_data` en este servidor.

Un proyecto de Compose lo usa como volumen externo:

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

### Tamaños {#sizes}

La lista no muestra los tamaños por sí sola, porque medirlos supone leer todos los archivos de todos los volúmenes. Selecciona **Medir tamaños** para medirlos una vez: el panel recorre la carpeta de cada volumen con la prioridad de CPU y de disco más baja, sin seguir los enlaces simbólicos, y se detiene tras un minuto o dos millones de archivos en total (el tamaño indica entonces "más de …"). Solo se hace una medición a la vez. Los volúmenes de otros drivers no muestran tamaño.

### Eliminar un volumen {#delete-a-volume}

**Eliminar** te pide que escribas el nombre del volumen. El panel se niega mientras algún contenedor use el volumen, aunque esté detenido: quita el contenedor primero. Los datos de un volumen eliminado no se pueden recuperar.

### Quitar los volúmenes sin usar {#remove-unused-volumes}

**Quitar los que no se usan** primero enumera los volúmenes que no usa ningún contenedor, en marcha o detenido, ninguno marcado. Marca los que quieras quitar, o selecciona **Seleccionar todo**, y confirma: el panel los quita uno a uno en una tarea con registro, y conserva un volumen que algún contenedor haya empezado a usar mientras tanto.

Los volúmenes sin usar de los proyectos de Compose y las aplicaciones del panel nunca están en esa lista; solo se nombran debajo: un proyecto detenido, o uno cuyos contenedores se quitaron con **Quitar contenedores**, sigue necesitando sus datos. Si ya no lo necesitas, elimina ese volumen con **Eliminar**, o elimina el proyecto con **Eliminar también sus volúmenes (se pierden los datos que contienen)**.

## Registros privados {#private-registries}

Para descargar imágenes privadas, por ejemplo de `ghcr.io` de GitHub, del registro de GitLab o de tu propio registro, guarda las credenciales del registro en la pestaña **Registros**:

1. Selecciona **Añadir registro**.
2. Escribe la **Dirección del registro**: el nombre de host y, si hace falta, el puerto, como `ghcr.io`, `registry.gitlab.com` o `registry.example.com:5000`. Para Docker Hub, escribe `docker.io`.
3. Escribe el **Usuario** y la **Contraseña o token**. Si el registro ofrece tokens que solo pueden leer imágenes, como un token de GitHub con `read:packages`, usa uno de ellos.
4. Selecciona **Probar**: el panel inicia sesión con ellos y te dice si el registro rechazó la contraseña, si no se pudo contactar o si su certificado no es de confianza.
5. Selecciona **Guardar**.

El panel guarda hasta 20 registros, un inicio de sesión por dirección. Solo inicia sesión por HTTPS; HTTP sin cifrar solo se acepta para `localhost` y `127.0.0.1`. El panel nunca cambia los ajustes de Docker, como sus `insecure-registries`.

**Editar** cambia el usuario o la contraseña; deja vacío **Contraseña o token** para conservar la guardada. Una dirección nueva necesita la contraseña de nuevo: una contraseña guardada solo se envía a la dirección con la que se guardó.

### Cuándo los usa el panel {#when-the-panel-uses-them}

El panel usa las credenciales de un registro cuando descarga una imagen de ese registro: **Descargar imagen**, **Ejecutar un contenedor**, cuando un proyecto de Compose se inicia, se guarda o actualiza sus imágenes (**Actualizar imágenes**), y cuando la [tienda de aplicaciones](./apps) instala, inicia o actualiza una aplicación. Una imagen pertenece al registro que aparece al principio de su nombre: `ghcr.io/acme/api:1.4` a `ghcr.io`, y un nombre sin host, como `nginx:alpine`, a Docker Hub (`docker.io`). El registro de la tarea nombra los registros cuyas credenciales usó.

Las imágenes de otros registros se descargan como antes, sin credenciales. Si guardas tu cuenta de Docker Hub (`docker.io`), el panel descarga las imágenes de Docker Hub, también las de la tienda de aplicaciones, con esa cuenta, dentro de su límite de descargas en lugar del límite anónimo.

### Cómo se guardan {#how-they-are-kept}

- En la base de datos del panel, que solo root puede leer. La lista solo muestra los últimos caracteres de la contraseña, y una clave de API de solo lectura solo ve las direcciones de los registros.
- Para cada comando que las necesita, el panel las escribe en una carpeta temporal de configuración de Docker en `/run/nefo-docker`, que solo root puede leer, se la pasa a Docker con `docker --config` y la borra al terminar el comando. La contraseña nunca aparece en una línea de comandos ni en un registro, y `/root/.docker/config.json` nunca se escribe. **Probar** funciona igual, con `docker login` leyendo la contraseña de su entrada estándar.
- Estos comandos no usan ningún asistente de credenciales de Docker (como `docker-credential-pass` o `docker-credential-secretservice`).

Las credenciales que guardaste tú con `docker login` en `/root/.docker/config.json` siguen funcionando para los registros de los que el panel no tiene credenciales. Pero un comando que usa las credenciales del panel no lee ese archivo: guarda en la pestaña **Registros** cada registro privado del que descarga imágenes un proyecto de Compose.

## Pasar a un servidor nuevo {#moving-to-a-new-server}

La copia de los [ajustes del panel](./backups#panel-settings) incluye, en el grupo **Docker** de [Mover un servidor completo](./restore-new-server#move-a-whole-server):

- las redes que creaste, con su subred, su puerta de enlace y su ajuste **Interna**. Una red creada fuera del panel con ajustes que el panel no pone (otro driver, IPv6, opciones del driver) queda **A mano**, una cuya subred se solapa con una red del servidor nuevo queda **Rechazado**, y una con el mismo nombre allí queda **Ya está aquí**;
- los registros privados con sus credenciales. Uno con la misma dirección allí queda **Ya está aquí**.

Docker debe estar instalado en el servidor nuevo, o estar en el software de la copia, que el traslado instala primero.

No se trasladan los contenedores que ejecutaste, los proyectos de Compose, las imágenes ni los volúmenes. Las aplicaciones de la tienda de aplicaciones vuelven con sus copias de aplicación (consulta [Copias de aplicaciones](./backups#app-backups)). Para trasladar un proyecto de Compose, copia su `compose.yaml` de `/var/lib/panel-compose/<name>/` y vuelve a crear el proyecto. Para trasladar los datos de un volumen, detén los contenedores que escriben en él, haz una copia **Carpeta** de su carpeta `/var/lib/docker/volumes/<name>/_data`, crea un volumen con el mismo nombre en el servidor nuevo y restaura allí la copia.

## Aplicaciones Docker de la tienda de aplicaciones {#docker-apps-from-the-app-store}

La [tienda de aplicaciones](./apps) instala aplicaciones Docker como Ghost, Uptime Kuma, n8n y Gitea. Se ejecutan como proyectos de Compose que el panel escribe a partir de la receta de cada aplicación:

- Sus archivos y datos están en `/var/lib/panel-apps/<name>`, y el proyecto de Compose se llama `panelapp-<name>`. No aparecen en la pestaña **Compose**, pero sus contenedores sí aparecen en la pestaña **Contenedores**.
- Pasan por las mismas comprobaciones de seguridad que tus propios proyectos.
- Cada aplicación Docker tiene su propio sitio web. Las aplicaciones de servicio como PostgreSQL, MongoDB y Ollama no tienen sitio web y solo escuchan en `127.0.0.1`.

Administra estas aplicaciones desde **Tienda de aplicaciones** → **Instaladas**, donde las inicias, detienes, actualizas y haces sus copias de seguridad. Consulta [Tienda de aplicaciones](./apps) para quitarlas, y [Copias de seguridad](./backups#app-backups) para sus copias de seguridad.

## Poner un contenedor en un sitio web {#put-a-container-on-a-website}

Un sitio web puede reenviar a sus visitantes al puerto de un contenedor en `127.0.0.1`. El servidor web actúa entonces como proxy inverso, y puedes darle al sitio un certificado SSL.

1. Publica el puerto del contenedor en `127.0.0.1`, por ejemplo `127.0.0.1:8081:80` en `compose.yaml`, o **Puerto en este servidor** `8081` en **Ejecutar un contenedor**.
2. Ve a **Sitios web** y selecciona **Agregar sitio web**.
3. Escribe el **Dominio**, como `app.example.com`.
4. En **Tipo**, elige **Aplicación (Node.js, Python, Java…) detrás de un proxy**.
5. En **Puerto en el que escucha la aplicación (127.0.0.1)**, escribe el mismo puerto, `8081`.
6. Deja vacío **Comando de inicio (opcional)**: Docker ejecuta la aplicación.
7. Selecciona **Crear sitio web**.

El puerto debe estar entre 1024 y 65535, y no ser el puerto del panel, 3306 (MariaDB), 5432 (PostgreSQL), 6379 (Redis), 11211 (Memcached), 33060 (el protocolo X de MySQL) ni 7809 (donde Nefo 0.25 y anteriores recibían los webhooks de Git). Dos sitios web de aplicaciones no pueden usar el mismo puerto, y un sitio web de aplicación no puede usar el puerto de un [programa en segundo plano](./system#background-programs).

Después obtén un certificado para el sitio: consulta [Certificados SSL](./ssl). Consulta [Sitios web](./websites) para los demás ajustes del sitio.

El tipo **Proxy inverso a otra dirección** también funciona para un contenedor: reenvía a cualquier dirección, como `http://127.0.0.1:8081`, con opciones para el encabezado Host, WebSocket y un límite de tiempo. Consulta [Sitios web de proxy inverso](./websites#reverse-proxy-websites).
