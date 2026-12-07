---
title: Docker
description: Chạy container và dự án Compose, mở terminal trong container, quản lý image, mạng và volume, tải image riêng tư, và đưa một container ra Internet qua website làm reverse proxy.
---

# Docker

Nefo cài Docker từ kho phần mềm của hệ điều hành và quản lý container, dự án Compose, image, mạng và volume ở trang **Docker**, với terminal trong từng container, và tải image riêng tư bằng thông tin đăng nhập bạn đã lưu. Nefo chỉ mở cổng của container trên 127.0.0.1, nên bạn truy cập chúng qua một website, và từ chối các dự án Compose làm máy chủ kém an toàn hơn, như container đặc quyền (privileged) hay cổng mở ra Internet.

Trang này hướng dẫn từng thẻ, các bước kiểm tra an toàn mà panel chạy với dự án Compose, cách các ứng dụng Docker từ Kho ứng dụng liên quan, và cách đưa một container ra Internet qua website.

## Cài Docker {#install-docker}

Vào **Phần mềm** → **Docker** và chọn **Cài**. Panel cài `docker.io` từ kho phần mềm của hệ điều hành, kèm plugin Compose nếu có. Mục **Docker** hiện ra trên menu khi đã cài Docker.

Nếu sau này thiếu plugin Compose, panel sẽ tự cài nó vào lần đầu bạn khởi động một dự án Compose.

Debian 12 không có sẵn Compose v2. Trên Debian 12, panel lấy plugin Compose, và chỉ riêng gói đó, từ kho của Docker (`download.docker.com`). Panel kiểm tra khoá ký của kho với khoá có sẵn trong Nefo, và ghim apt để bản thân Docker (`docker.io`) vẫn lấy từ Debian, kèm các bản vá bảo mật của Debian. Plugin được cập nhật cùng các gói khác của bạn. Khi gỡ Docker, kho này cũng được gỡ theo. Thẻ **Compose** hiện phiên bản của plugin và nguồn của nó.

Trên Debian 13, lệnh `docker` nằm trong một gói riêng là `docker-cli`, còn Compose v2 là gói `docker-compose` của Debian. Panel cài cả hai cùng với Docker, từ Debian.

Để gỡ Docker, xem trang [Phần mềm](./software#when-an-uninstall-is-refused). Việc gỡ bị từ chối khi còn container, dự án Compose hoặc ứng dụng Docker.

## Vì sao cổng chỉ mở trên 127.0.0.1 {#why-ports-stay-on-127-0-0-1}

Cổng do Docker mở sẽ bỏ qua tường lửa ufw: một container mở cổng trên mọi địa chỉ sẽ lộ ra Internet, bất kể ufw cấu hình thế nào. Vì vậy panel:

- chỉ mở cổng của các container nó khởi động trên `127.0.0.1`;
- từ chối dự án Compose mở cổng trên bất kỳ địa chỉ nào khác.

Để đưa một container ra Internet, hãy đặt một website phía trước nó. Xem [Đưa container lên một website](#put-a-container-on-a-website).

## Container {#containers}

Thẻ **Container** liệt kê mọi container trên máy chủ, đang chạy hay không, cùng image, trạng thái, cổng và mạng. Container của dự án Compose và của ứng dụng từ Kho ứng dụng cũng hiện ở đây.

Dòng của mỗi container có nút **Bật** hoặc **Dừng**, các thao tác khác nằm trong menu của nó:

| Thao tác | Tác dụng |
|---|---|
| **Bật** / **Dừng** | Khởi động hoặc dừng container |
| **Terminal** | Mở dòng lệnh bên trong container. Chỉ có với container đang chạy |
| **Khởi động lại** | Khởi động lại container |
| **Log** | Hiện 200 dòng output cuối cùng, kèm thời gian |
| **Xóa** | Xóa container, kể cả khi nó đang chạy |

::: warning
**Xóa** làm mất dữ liệu của container nếu dữ liệu không được lưu trong volume.
:::

### Chạy một container {#run-a-container}

1. Ở thẻ **Container**, chọn **Chạy container**.
2. Điền:
   - **Image**, ví dụ `nginx:alpine`;
   - **Tên container**, ví dụ `my-app`;
   - **Cổng trên máy chủ** (1024 đến 65535) và **Cổng trong container**, nếu container có phục vụ gì đó;
   - **Biến môi trường (mỗi dòng một TÊN=giá trị)**, ví dụ `TZ=UTC`.
3. Chọn **Chạy**.

Panel tải image nếu cần và khởi động container với chính sách khởi động lại `unless-stopped`, nên container sẽ tự chạy lại sau khi máy chủ khởi động lại. Cổng chỉ được mở trên `127.0.0.1`.

### Terminal trong container {#terminal-in-a-container}

Chọn **Terminal** để mở dòng lệnh bên trong một container đang chạy. Panel dùng `bash` nếu image có, nếu không thì dùng `sh`. Phiên kết thúc khi bạn đóng cửa sổ hoặc sau 30 phút không gõ gì.

## Dự án Compose {#compose-projects}

Mỗi dự án Compose là một tệp `compose.yaml` chạy nhiều container cùng nhau. Panel lưu mỗi dự án trong `/var/lib/panel-compose/<name>/compose.yaml`, chỉ root đọc được, và chạy nó dưới tên dự án Compose `panel-<name>`.

### Tạo dự án {#create-a-project}

1. Vào **Docker** → **Compose** và chọn **Dự án mới**.
2. Nhập **Tên dự án**: chữ thường, chữ số và dấu gạch ngang, tối đa 40 ký tự. Container sẽ có tên `panel-<name>-<service>-1`.
3. Viết nội dung vào ô `compose.yaml`. **Chèn ví dụ** điền sẵn một ví dụ nhỏ chạy được.
4. Chọn **Tạo và khởi động**.

Panel kiểm tra tệp, lưu lại rồi khởi động các container, tải các image cần thiết. Đường dẫn tương đối trong tệp, ví dụ `./data:/data`, được tính từ thư mục của dự án.

Một dự án tối giản:

```yaml
services:
  web:
    image: traefik/whoami
    restart: unless-stopped
    ports:
      - "127.0.0.1:8081:80"
```

`compose.yaml` tối đa 64 KB.

### Sửa dự án {#edit-a-project}

Mở menu của dự án và chọn **Sửa**. Sửa tệp rồi chọn **Lưu và áp dụng**. Panel kiểm tra tệp mới, lưu lại, và tạo lại các container có cấu hình thay đổi. Container của các dịch vụ bạn đã bỏ khỏi tệp cũng bị gỡ.

### Thao tác với dự án {#project-actions}

| Thao tác | Tác dụng |
|---|---|
| **Bật** | Kiểm tra tệp và khởi động các container |
| **Dừng** | Dừng các container |
| **Khởi động lại** | Khởi động lại các container |
| **Cập nhật image** | Kiểm tra tệp, tải image mới hơn và tạo lại các container |
| **Gỡ container** | Dừng và gỡ các container. Volume và `compose.yaml` được giữ lại |
| **Log** | 200 dòng cuối của mỗi container |
| **Xóa** | Gỡ container, mạng và thư mục dự án cùng `compose.yaml`. Đánh dấu **Xóa luôn các volume (dữ liệu trong đó sẽ mất)** để xóa cả volume. Image được giữ lại |

### Kiểm tra an toàn {#safety-checks}

Trước khi lưu một dự án, và trước mỗi lần khởi động hay cập nhật, panel hỏi Compose cấu hình cuối cùng, sau khi đã xử lý include, extends và biến. Panel từ chối dự án có thể làm yếu máy chủ:

| Bị từ chối | Lý do |
|---|---|
| `privileged: true` | Container đặc quyền có toàn quyền trên máy chủ |
| `network_mode`, `pid`, `ipc`, `userns_mode` hoặc `cgroup` đặt là `host`, hoặc một mạng tên `host` hay dùng driver `host` | Container sẽ dùng chung namespace của máy chủ |
| `network_mode`, `pid` hoặc `ipc` đặt là `container:<name>` với một container nằm ngoài dự án | Container sẽ dùng chung mạng hoặc tiến trình của một container khác. Với một service trong cùng dự án, hãy dùng `service:<name>` |
| Bất kỳ `cap_add` nào | Cấp thêm đặc quyền cho container |
| Bất kỳ `devices` hoặc `device_cgroup_rules` nào | Giao thiết bị của máy chủ cho container |
| `security_opt` khác `no-new-privileges` | Các tùy chọn như `seccomp=unconfined` hoặc `apparmor=unconfined` nới lỏng giới hạn bảo mật của container |
| Bất kỳ `sysctls` nào | Tham số nhân |
| Cổng không có `127.0.0.1` hoặc `::1` làm địa chỉ máy chủ, ví dụ `"8080:80"`, hoặc cổng không ghi số cổng mở ra | Docker sẽ lắng nghe trên mọi địa chỉ, vượt qua tường lửa |
| Gắn (bind mount) `/etc`, `/root`, `/boot`, `/proc`, `/sys`, `/dev`, hoặc bất cứ thứ gì bên trong chúng | Thư mục hệ thống cho container quyền điều khiển máy chủ |
| Gắn socket Docker, `/var/run/docker.sock` hoặc `/run/docker.sock`, hoặc một thư mục chứa nó, như `/`, `/var`, `/var/run` hoặc `/run` | Socket cho container quyền điều khiển Docker, tức là cả máy chủ |
| Named volume có tùy chọn `device` là một đường dẫn như trên, và secret hay config đọc từ đường dẫn như vậy | Cùng các thư mục đó, gắn theo cách khác |

Đường dẫn được kiểm tra cả như đã viết lẫn sau khi lần theo liên kết tượng trưng. `/etc/localtime` và `/etc/timezone` được phép gắn ở chế độ chỉ đọc (`:ro`), để container dùng múi giờ của máy chủ.

Khi một bước kiểm tra không đạt, trình soạn thảo cho biết dịch vụ và thiết lập nào bị từ chối. Không có gì được lưu hay khởi động.

## Image {#images}

Thẻ **Image** liệt kê các image trên máy, cùng dung lượng, ngày tạo và các container đang dùng chúng (**Được dùng bởi**).

- **Tải image** tải về một image, như `nginx:alpine` hay `ghcr.io/acme/api:1.4`, hoặc bản mới hơn của nó khi tag đã chuyển sang bản khác, trong một tác vụ có nhật ký. Với registry đã lưu ở thẻ **Registry**, panel đăng nhập bằng thông tin đã lưu (xem [Registry riêng](#private-registries)).
- **Xóa** xóa một image. Nếu có container đang dùng, panel nêu tên các container đó và hỏi lại trước khi vẫn xóa image.
- **Xóa image không dùng** xóa mọi image không container nào dùng. Chúng sẽ được tải lại khi cần.

Image cũng được tải khi bạn chạy container, khởi động dự án Compose, hoặc chọn **Cập nhật image**.

## Mạng {#networks}

Các container trong cùng một mạng gọi được nhau bằng tên: trong một mạng có hai container tên `api` và `db`, `api` kết nối tới `db` qua địa chỉ `db`.

Thẻ **Mạng** liệt kê các mạng của Docker: mạng riêng của Docker (`bridge`, `host` và `none`), mạng của dự án Compose và ứng dụng từ Kho ứng dụng, và mạng của bạn. Mỗi mạng hiện driver, subnet và gateway, có phải **Nội bộ** hay không, dự án Compose hoặc ứng dụng sở hữu nó, và các container trong mạng, đang chạy hay đã dừng, cùng địa chỉ và bí danh của chúng. Cột **Mạng** của thẻ **Container** cho biết mỗi container nằm trong những mạng nào.

### Tạo mạng {#create-a-network}

1. Vào **Docker** → **Mạng** và chọn **Mạng mới**.
2. Nhập **Tên mạng**: từ 2 đến 64 chữ cái, chữ số, dấu chấm, gạch ngang hoặc gạch dưới. `bridge`, `host`, `none` và các tên bắt đầu bằng `panel-` hoặc `panelapp-` được dành cho Docker và cho dự án, ứng dụng của panel.
3. Không bắt buộc: nhập **Subnet (không bắt buộc)** từ `/8` đến `/29`, ví dụ `172.30.0.0/24`, và một **Gateway (không bắt buộc)** nằm trong subnet đó. Để trống subnet thì Docker tự chọn một subnet còn trống; để trống gateway thì gateway là địa chỉ đầu tiên của subnet.
4. Không bắt buộc: chọn **Nội bộ: các container trong mạng gọi được nhau nhưng không ra được Internet**.
5. Chọn **Tạo**.

Panel từ chối subnet trùng với một mạng Docker khác hoặc với một địa chỉ của chính máy chủ, và các dải `0.0.0.0/8`, `127.0.0.0/8`, `169.254.0.0/16` cùng dải từ `224.0.0.0` trở lên.

Panel chỉ tạo mạng bridge, với địa chỉ IPv4. Mạng overlay, macvlan và ipvlan cần swarm hoặc các module kernel mà một máy chủ đơn lẻ không cần đến.

### Kết nối container {#connect-a-container}

Trên dòng của một mạng, chọn **Kết nối container**, chọn **Container** và, nếu muốn, một **Bí danh (không bắt buộc)**: một tên khác mà các container khác trong mạng dùng để gọi nó. Container vào mạng ngay, kể cả khi đang chạy, và vẫn giữ các mạng khác của nó. Dấu **×** cạnh một container trong mạng sẽ ngắt kết nối nó.

Container của dự án Compose nhận lại các mạng ghi trong `compose.yaml` mỗi khi Compose tạo lại chúng (**Lưu và áp dụng**, **Cập nhật image**): để giữ container của một dự án trong một mạng, hãy khai báo mạng đó trong `compose.yaml` của dự án dưới dạng mạng external.

### Xóa mạng {#delete-a-network}

**Xóa** gỡ một mạng không có container nào dùng, dù đang chạy hay đã dừng: hãy ngắt kết nối chúng trước. Không xóa được mạng riêng của Docker, còn mạng của dự án Compose và ứng dụng sẽ được gỡ cùng với dự án hoặc ứng dụng đó.

## Volume {#volumes}

Volume giữ dữ liệu của container ở bên ngoài container, nên dữ liệu vẫn còn khi container bị xóa hoặc tạo lại.

Thẻ **Volume** liệt kê các volume của Docker cùng các container dùng chúng, đang chạy hay đã dừng, và dự án Compose hoặc ứng dụng sở hữu chúng. Volume mà Docker tạo cho một container mà không đặt tên được đánh dấu **Ẩn danh**.

### Tạo volume {#create-a-volume}

Chọn **Volume mới**, nhập **Tên volume** (từ 2 đến 64 chữ cái, chữ số, dấu chấm, gạch ngang hoặc gạch dưới) và chọn **Tạo**. Volume dùng driver `local` của Docker: dữ liệu nằm ở `/var/lib/docker/volumes/<name>/_data` trên máy chủ này.

Một dự án Compose dùng nó dưới dạng volume external:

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

### Dung lượng {#sizes}

Danh sách không tự hiện dung lượng, vì đo dung lượng phải đọc mọi tệp của mọi volume. Chọn **Đo dung lượng** để đo một lần: panel duyệt thư mục của từng volume với mức ưu tiên CPU và ổ đĩa thấp nhất, không đi theo liên kết tượng trưng, và dừng sau một phút hoặc hai triệu tệp tổng cộng (khi đó dung lượng hiện là "hơn …"). Mỗi lúc chỉ chạy một lần đo. Volume của driver khác không có dung lượng.

### Xóa volume {#delete-a-volume}

**Xóa** yêu cầu bạn gõ tên volume. Panel từ chối khi còn container dùng volume, kể cả container đã dừng: hãy xóa container trước. Dữ liệu của volume đã xóa không thể khôi phục.

### Xóa các volume không dùng {#remove-unused-volumes}

**Xóa volume không dùng** trước hết liệt kê các volume không container nào dùng, đang chạy hay đã dừng, chưa volume nào được chọn. Đánh dấu những volume muốn xóa, hoặc nhấn **Chọn tất cả**, rồi xác nhận: panel xóa từng volume đã chọn trong một tác vụ có nhật ký, và giữ lại volume nào vừa có container bắt đầu dùng trong lúc đó.

Các volume không dùng của dự án Compose và ứng dụng của panel không bao giờ nằm trong danh sách đó, chỉ được nêu tên bên dưới: một dự án đã dừng, hoặc đã gỡ container bằng **Gỡ container**, vẫn cần dữ liệu của nó. Nếu không cần nữa, hãy xóa volume đó bằng **Xóa**, hoặc xóa dự án với **Xóa luôn các volume (dữ liệu trong đó sẽ mất)**.

## Registry riêng {#private-registries}

Để tải image riêng tư, chẳng hạn từ `ghcr.io` của GitHub, registry của GitLab hay registry của riêng bạn, hãy lưu thông tin đăng nhập của registry ở thẻ **Registry**:

1. Chọn **Thêm registry**.
2. Nhập **Địa chỉ registry**: tên host và, nếu cần, cổng, ví dụ `ghcr.io`, `registry.gitlab.com` hoặc `registry.example.com:5000`. Với Docker Hub, nhập `docker.io`.
3. Nhập **Tên người dùng** và **Mật khẩu hoặc token**. Nếu registry có loại token chỉ được đọc image, như token GitHub với quyền `read:packages`, hãy dùng loại đó.
4. Chọn **Kiểm tra**: panel đăng nhập bằng thông tin này và cho biết registry có từ chối mật khẩu không, có kết nối được không, hay chứng chỉ của nó không được tin cậy.
5. Chọn **Lưu**.

Panel giữ tối đa 20 registry, mỗi địa chỉ một thông tin đăng nhập. Panel chỉ đăng nhập qua HTTPS; HTTP thường chỉ được chấp nhận với `localhost` và `127.0.0.1`. Panel không bao giờ đổi thiết lập của Docker, như `insecure-registries`.

**Sửa** đổi tên người dùng hoặc mật khẩu; để trống **Mật khẩu hoặc token** để giữ giá trị đã lưu. Địa chỉ mới cần nhập lại mật khẩu: mật khẩu đã lưu chỉ được gửi tới đúng địa chỉ mà nó được lưu cùng.

### Khi nào panel dùng chúng {#when-the-panel-uses-them}

Panel dùng thông tin đăng nhập của một registry khi tải image của registry đó: **Tải image**, **Chạy container**, khi một dự án Compose khởi động, được lưu hoặc cập nhật image (**Cập nhật image**), và khi [Kho ứng dụng](./apps) cài đặt, khởi động hoặc cập nhật một ứng dụng. Một image thuộc registry ở đầu tên của nó: `ghcr.io/acme/api:1.4` thuộc `ghcr.io`, còn tên không có host, như `nginx:alpine`, thuộc Docker Hub (`docker.io`). Nhật ký của tác vụ nêu tên các registry đã dùng thông tin đăng nhập.

Image của các registry khác được tải như trước, không kèm thông tin đăng nhập. Khi bạn lưu tài khoản Docker Hub (`docker.io`), panel tải image của Docker Hub, kể cả image của Kho ứng dụng, bằng tài khoản đó, theo giới hạn tải của tài khoản thay vì giới hạn cho người dùng ẩn danh.

### Cách lưu giữ {#how-they-are-kept}

- Trong cơ sở dữ liệu của panel, chỉ root đọc được. Danh sách chỉ hiện vài ký tự cuối của mật khẩu, và khóa API chỉ đọc chỉ thấy địa chỉ của các registry.
- Với mỗi lệnh cần đến, panel ghi chúng vào một thư mục cấu hình Docker tạm trong `/run/nefo-docker`, chỉ root đọc được, đưa cho Docker bằng `docker --config`, và xóa thư mục khi lệnh kết thúc. Mật khẩu không bao giờ nằm trên dòng lệnh hay trong nhật ký, và `/root/.docker/config.json` không bao giờ bị ghi. **Kiểm tra** cũng làm như vậy, với `docker login` đọc mật khẩu từ đầu vào chuẩn.
- Các lệnh này không dùng credential helper nào của Docker (như `docker-credential-pass` hay `docker-credential-secretservice`).

Thông tin bạn tự lưu bằng `docker login` trong `/root/.docker/config.json` vẫn dùng được cho các registry mà panel không có thông tin đăng nhập. Nhưng lệnh nào dùng thông tin đăng nhập của panel thì không đọc tệp đó: hãy lưu ở thẻ **Registry** mọi registry riêng mà một dự án Compose tải image từ đó.

## Chuyển sang máy chủ mới {#moving-to-a-new-server}

Bản sao lưu [thiết lập panel](./backups#panel-settings) chứa, trong nhóm **Docker** của [Chuyển toàn bộ máy chủ](./restore-new-server#move-a-whole-server):

- các mạng bạn đã tạo, cùng subnet, gateway và thiết lập **Nội bộ**. Mạng tạo ngoài panel với thiết lập mà panel không đặt (driver khác, IPv6, tùy chọn của driver) là **Làm thủ công**, mạng có subnet trùng với một mạng của máy chủ mới là **Bị từ chối**, còn mạng trùng tên ở đó là **Đã có ở đây**;
- các registry riêng cùng thông tin đăng nhập. Registry trùng địa chỉ ở đó là **Đã có ở đây**.

Máy chủ mới phải đã cài Docker, hoặc Docker phải có trong phần mềm của bản sao lưu, được cài trước tiên trong quá trình chuyển.

Container bạn tự chạy, dự án Compose, image và volume không được chuyển. Ứng dụng từ Kho ứng dụng quay lại cùng bản sao lưu ứng dụng của chúng (xem [Sao lưu ứng dụng](./backups#app-backups)). Để chuyển một dự án Compose, hãy chép `compose.yaml` của nó từ `/var/lib/panel-compose/<name>/` và tạo lại dự án. Để chuyển dữ liệu của một volume, hãy dừng các container ghi vào nó, sao lưu thư mục `/var/lib/docker/volumes/<name>/_data` bằng một bản sao lưu **Thư mục**, tạo một volume cùng tên trên máy chủ mới, rồi khôi phục bản sao lưu vào đó.

## Ứng dụng Docker từ Kho ứng dụng {#docker-apps-from-the-app-store}

[Kho ứng dụng](./apps) cài các ứng dụng Docker như Ghost, Uptime Kuma, n8n và Gitea. Chúng chạy dưới dạng dự án Compose mà panel viết từ công thức của từng ứng dụng:

- Tệp và dữ liệu của chúng nằm trong `/var/lib/panel-apps/<name>`, và dự án Compose có tên `panelapp-<name>`. Chúng không hiện ở thẻ **Compose**, nhưng container của chúng hiện ở thẻ **Container**.
- Chúng qua cùng các bước kiểm tra an toàn như dự án của bạn.
- Mỗi ứng dụng Docker có website riêng. Các ứng dụng dịch vụ như PostgreSQL, MongoDB và Ollama không có website và chỉ lắng nghe trên `127.0.0.1`.

Hãy quản lý các ứng dụng này ở **Kho ứng dụng** → **Đã cài**, nơi bạn khởi động, dừng, cập nhật và sao lưu chúng. Xem trang [Kho ứng dụng](./apps) về cách gỡ, và trang [Sao lưu](./backups#app-backups) về bản sao lưu của chúng.

## Đưa container lên một website {#put-a-container-on-a-website}

Một website có thể chuyển khách truy cập tới cổng của container trên `127.0.0.1`. Khi đó web server đóng vai trò reverse proxy, và bạn có thể cấp chứng chỉ SSL cho site.

1. Mở cổng của container trên `127.0.0.1`, ví dụ `127.0.0.1:8081:80` trong `compose.yaml`, hoặc **Cổng trên máy chủ** là `8081` trong **Chạy container**.
2. Vào **Website** và chọn **Thêm website**.
3. Nhập **Tên miền**, ví dụ `app.example.com`.
4. Ở ô **Loại**, chọn **Ứng dụng (Node.js, Python, Java…) qua proxy**.
5. Ở ô **Cổng ứng dụng lắng nghe (127.0.0.1)**, nhập đúng cổng đó, `8081`.
6. Để trống ô **Lệnh khởi động (không bắt buộc)**: Docker đã chạy ứng dụng.
7. Chọn **Tạo website**.

Cổng phải nằm trong khoảng 1024 đến 65535, và không được là cổng của panel, 3306 (MariaDB), 5432 (PostgreSQL), 6379 (Redis), 11211 (Memcached), 33060 (giao thức X của MySQL) hay 7809 (nơi Nefo 0.25 trở về trước nhận webhook Git). Hai website ứng dụng không dùng chung một cổng được, và website ứng dụng không dùng được cổng của một [chương trình nền](./system#background-programs).

Sau đó hãy lấy chứng chỉ cho site, xem [Chứng chỉ SSL](./ssl). Xem trang [Website](./websites) về các thiết lập khác của site.

Loại **Reverse proxy tới một địa chỉ khác** cũng dùng được cho container: nó chuyển tiếp tới bất kỳ địa chỉ nào, như `http://127.0.0.1:8081`, với các tùy chọn cho header Host, WebSocket và thời gian chờ. Xem [Website reverse proxy](./websites#reverse-proxy-websites).
