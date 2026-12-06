---
title: Bảo mật
description: Cách Nefo bảo vệ việc đăng nhập vào chính nó, và cách dùng kiểm tra bảo mật, tường lửa, fail2ban cùng các jail cho website, cài đặt SSH, chặn quốc gia cho toàn máy chủ, chuyển tiếp cổng, tường lửa ứng dụng web, khóa file và trình quét mã độc.
---

# Bảo mật

Nefo chạy với quyền root, nên trước hết nó tự bảo vệ việc đăng nhập vào panel: địa chỉ bí mật trên một cổng ngẫu nhiên, HTTPS ngay từ lần chạy đầu, xác thực hai lớp, giới hạn đăng nhập và nhật ký hoạt động. Nefo cũng quản lý tường lửa (ufw), fail2ban, cài đặt SSH, chặn quốc gia cho toàn máy chủ và chuyển tiếp cổng, có chốt chặn để bạn không tự khóa mình ở ngoài, và bảo vệ website bằng các jail fail2ban, tường lửa ứng dụng web, giới hạn tốc độ, chặn địa chỉ IP và trình quét mã độc có thể chạy theo lịch.

Trang này gồm:

- lớp bảo vệ của chính panel: địa chỉ ẩn, HTTPS, giới hạn đăng nhập, xác thực hai lớp, phiên đăng nhập và nhật ký hoạt động;
- [kiểm tra bảo mật](./security-check), liệt kê các cài đặt khiến máy chủ bị hở và chỗ sửa từng cái;
- tường lửa (ufw), fail2ban cùng các jail cho website, cài đặt SSH, chặn quốc gia cho toàn máy chủ và chuyển tiếp cổng, ở trang **Tường lửa & SSH**;
- bảo mật website: tường lửa ứng dụng web, giới hạn tốc độ, chặn địa chỉ IP, chặn quốc gia, khóa file và quét mã độc, bằng tay hoặc theo lịch.

Để báo cáo lỗ hổng, xem [chính sách bảo mật](../security-policy).

## Kiểm tra bảo mật {#security-check}

**Kiểm tra bảo mật**, trong nhóm **Bảo mật** ở menu bên trái, chạy 28 bước kiểm tra nhanh trên máy chủ, như đăng nhập SSH bằng mật khẩu, tường lửa, bản cập nhật bảo mật đang chờ, cơ sở dữ liệu mở ra Internet, cổng Docker, file mà website lỡ để lộ ra ngoài và chứng chỉ. Mỗi phát hiện có liên kết tới trang để sửa nó. Việc kiểm tra chạy khi bạn yêu cầu và mỗi ngày một lần. Xem [Kiểm tra bảo mật](./security-check).

## Lớp bảo vệ của chính panel {#the-panel-s-own-protection}

### Đường dẫn bí mật {#hidden-entrance-path}

Trình cài đặt chọn ngẫu nhiên một cổng từ 20000 đến 49999 và một đường dẫn bí mật gồm 12 chữ thường và chữ số. Panel chỉ trả lời dưới đường dẫn đó, ví dụ `https://203.0.113.10:28443/k3x9p2qa7m1z/`. Mọi URL khác trên cổng này đều trả về `404`, nên công cụ dò quét không biết có panel đang chạy.

Nếu quên địa chỉ, hãy chạy lệnh sau trên máy chủ:

```sh
nefo info
```

Lệnh in ra URL với địa chỉ IP đầu tiên của máy chủ, và cả với tên miền của panel khi đã có (xem bên dưới). Nếu máy chủ có một địa chỉ công khai riêng, hãy chạy `nefo info --host 203.0.113.10` để in URL với địa chỉ đó.

Cổng và đường dẫn được lưu ở mục `listen` và `entrance` trong `/etc/nefo/config.json`. Panel không có chỗ nào để đổi chúng. Muốn đổi đường dẫn bằng tay, hãy đặt `entrance` thành 8 đến 32 chữ thường và chữ số, rồi chạy `systemctl restart nefo`.

### Các cổng của panel luôn được giữ {#socket-activation}

systemd giữ cổng của panel và [cổng của công cụ database](./databases#tools-port) bằng hai socket unit, `nefo.socket` và `nefo-tools.socket`, và trao chúng cho panel mỗi lần panel khởi động. Trong lúc panel khởi động lại (cập nhật, **Khởi động lại panel**, `systemctl restart nefo`), các cổng vẫn bị giữ, nên không chương trình nào khác trên máy chủ, như code của một website, có thể lắng nghe trên đó và hiện một trang đăng nhập của riêng nó.

Panel ghi cả hai unit từ `/etc/nefo/config.json` mỗi lần khởi động. Panel cập nhật từ 0.25.0 trở về trước ghi chúng ở lần khởi động đầu tiên và tự chuyển sang chúng vài giây sau đó, không nhả cổng. Để dừng panel, hãy dừng cả ba unit: `systemctl stop nefo.socket nefo-tools.socket nefo`. Nếu chỉ chạy `systemctl stop nefo`, kết nối tiếp theo tới cổng sẽ khởi động lại panel. Để tắt hẳn các unit, chạy `systemctl disable --now nefo.socket nefo-tools.socket`: khi đó panel tự lắng nghe trên các cổng của nó như trước, và các cổng bị bỏ trống trong chốc lát mỗi lần panel khởi động lại. Để bật lại, chạy `systemctl enable nefo.socket nefo-tools.socket` rồi `nefo sockets switch`, lệnh này chuyển panel sang các unit mà không nhả cổng.

### HTTPS ngay từ lần chạy đầu {#https-from-the-first-start}

Panel dùng HTTPS (TLS 1.2 trở lên) ngay từ lần chạy đầu tiên. Nó tự tạo một chứng chỉ tự ký trong `/var/lib/nefo/tls/`, nên lần đầu trình duyệt sẽ cảnh báo. Để hết cảnh báo, hãy xin chứng chỉ Let's Encrypt miễn phí cho một tên miền trỏ về máy chủ này:

1. Cài web server ở trang **Website** nếu chưa cài. Let's Encrypt kiểm tra tên miền qua cổng 80, và web server sẽ trả lời.
2. Trỏ bản ghi A của tên miền về máy chủ, không qua proxy hay CDN.
3. Vào **Cài đặt** → **Chứng chỉ**.
4. Nhập **Tên miền của panel**, ví dụ `panel.example.com`, rồi chọn **Xin chứng chỉ**.
5. Mở panel tại `https://panel.example.com:28443/k3x9p2qa7m1z/`, thay bằng cổng và đường dẫn của bạn.

Chứng chỉ tự động gia hạn như chứng chỉ của website; nếu gia hạn lỗi, panel thử lại sau mỗi 12 giờ. Muốn bỏ chứng chỉ, chọn **Xóa**: panel quay lại dùng chứng chỉ tự ký. Xem thêm về chứng chỉ ở trang [Chứng chỉ SSL](./ssl).

### Giới hạn đăng nhập {#sign-in-limits}

- Sai 5 lần trong 15 phút thì địa chỉ đó bị khóa 15 phút. Trang đăng nhập sẽ báo "Bạn đã nhập sai quá nhiều lần. Hãy thử lại sau … giây."
- Sai mật khẩu và sai mã xác thực hai lớp đều bị tính. Nhập sai mật khẩu hiện tại trong các form đổi mật khẩu và 2FA ở trang **Tài khoản** cũng bị tính. Form **Tạo khóa** cho khóa API cũng vậy.
- Các lần thử gửi cùng lúc được tính ngay cả trước khi có kết quả: khi số lần sai và số lần đang kiểm tra của một địa chỉ cộng lại đủ 5, các lần thử tiếp theo nhận thông báo "Có quá nhiều lượt đăng nhập cùng lúc. Hãy đợi vài giây rồi thử lại." Vì vậy script gửi thật nhiều mật khẩu cùng lúc vẫn chỉ được thử 5 lần.
- Panel kiểm tra tối đa hai mật khẩu cùng lúc (một, trên máy chủ có ít hơn bốn CPU), bất kể ai gửi, nên một loạt đăng nhập ồ ạt không chiếm hết CPU được. Lần thử nào đã chờ tới lượt 2 giây sẽ nhận cùng thông báo đó.
- Địa chỉ IPv6 được tính theo dải /64, vì một người thường dùng cả dải /64.
- Đăng nhập thành công thì số lần sai được xóa.
- Sai tên đăng nhập và sai mật khẩu cho cùng một thông báo và mất cùng thời gian, nên trang đăng nhập không để lộ tên đăng nhập nào có thật.
- Panel tính theo địa chỉ kết nối trực tiếp tới nó và bỏ qua `X-Forwarded-For`. Nếu đặt proxy trước panel, mọi người truy cập sẽ dùng chung một bộ đếm.

Mật khẩu được lưu dưới dạng mã băm bcrypt, không bao giờ ở dạng rõ.

::: tip
Nếu tự khóa mình, hãy chờ 15 phút. Bộ đếm nằm trong bộ nhớ, nên khởi động lại panel trên máy chủ (`systemctl restart nefo`) cũng xóa được nó.
:::

### Phiên đăng nhập và đăng xuất {#sessions-and-signing-out}

- Mỗi lần đăng nhập có hiệu lực 12 giờ. Hết thời gian đó bạn phải đăng nhập lại, kể cả khi đang dùng.
- Để đăng xuất, mở menu tài khoản ở góc trên bên phải và chọn **Đăng xuất**.
- Đổi mật khẩu sẽ đăng xuất bạn trên mọi thiết bị. Lệnh `nefo reset-password` trên máy chủ cũng vậy. Cả hai cũng thu hồi các khóa API của bạn, trừ khi bạn giữ lại (xem [Đổi mật khẩu panel](#change-the-panel-password)).
- Khi một phiên kết thúc vì đăng xuất hay đổi mật khẩu, các web terminal và terminal container mở bằng phiên đó cũng đóng: ngay lập tức, hoặc trong vòng 30 giây sau `nefo reset-password`.
- Cookie phiên không đọc được bằng script, chỉ gửi qua HTTPS và chỉ gửi tới đường dẫn của panel.

### Header bảo mật {#security-headers}

Mọi trang đều kèm Content Security Policy chặt, chỉ cho phép script từ chính panel. Panel cũng gửi `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer` (để đường dẫn bí mật không lọt vào log của website khác) và `Permissions-Policy` tắt camera, micro và vị trí. Mọi thao tác thay đổi đều cần một header mà website khác không gửi được, nhờ vậy chặn được tấn công giả mạo request (CSRF).

## Xác thực hai lớp {#two-factor-authentication}

Xác thực hai lớp (2FA) yêu cầu mã 6 số từ ứng dụng xác thực mỗi lần đăng nhập, nên lộ mật khẩu thôi là chưa đủ để vào panel. Ứng dụng nào hỗ trợ mã theo thời gian chuẩn cũng dùng được, như Google Authenticator, Authy hoặc 2FAS. Khi 2FA còn tắt, panel coi "Chưa bật xác thực hai lớp" là vấn đề nghiêm trọng.

### Bật 2FA {#turn-on-2fa}

1. Vào **Tài khoản** ở menu bên trái. Bạn cũng có thể mở menu tài khoản và chọn **Mật khẩu và 2FA**.
2. Ở mục **Xác thực hai lớp**, chọn **Thiết lập**.
3. Quét mã QR bằng ứng dụng, hoặc nhập **Khóa thiết lập** vào ứng dụng. Tài khoản sẽ hiện với tên Nefo.
4. Nhập mã 6 số mà ứng dụng hiển thị rồi chọn **Bật**.

Từ đó, trang đăng nhập sẽ hỏi **Mã xác thực hai lớp** sau khi bạn nhập mật khẩu.

Mã đổi sau mỗi 30 giây. Panel chấp nhận cả mã ngay trước và ngay sau, phòng khi đồng hồ hai bên lệch nhau một chút. Mỗi mã chỉ dùng được một lần: nếu mã bị từ chối, hãy chờ mã tiếp theo.

### Tắt 2FA {#turn-off-2fa}

Ở trang **Tài khoản**, mục **Xác thực hai lớp**, nhập **Mật khẩu** và một **Mã** hiện tại, rồi chọn **Tắt**.

### Khi mất điện thoại {#if-you-lose-your-phone}

Nefo không có mã dự phòng. Bạn lấy lại quyền vào panel qua máy chủ: đăng nhập SSH bằng root và chạy:

```sh
nefo reset-password --disable-2fa
```

Lệnh này đặt mật khẩu ngẫu nhiên mới cho tài khoản `admin`, tắt 2FA, đăng xuất mọi phiên và in ra mật khẩu mới. Hãy đăng nhập bằng mật khẩu đó, đổi mật khẩu và thiết lập lại 2FA. Xem trang [Dòng lệnh](./cli).

::: warning
Khi không còn điện thoại, quyền root trên máy chủ là cách duy nhất để vào lại panel. Hãy giữ cẩn thận SSH key hoặc mật khẩu root, hoặc quyền vào web console của nhà cung cấp VPS.
:::

## Đổi mật khẩu panel {#change-the-panel-password}

1. Vào **Tài khoản** → **Đổi mật khẩu**.
2. Nhập **Mật khẩu hiện tại**, rồi nhập **Mật khẩu mới** hai lần (**Nhập lại mật khẩu mới**). Mật khẩu phải dài từ 12 đến 72 ký tự.
3. Để bật **Xóa luôn các khóa API của tôi**, trừ khi bạn chắc chắn không ai khác biết mật khẩu cũ. Ai biết mật khẩu đó đều có thể đã tự tạo khóa API. Script dùng khóa của bạn sẽ ngừng chạy cho đến khi bạn cấp khóa mới (xem [Khóa API](./api)).
4. Chọn **Đổi mật khẩu**.

Bạn sẽ bị đăng xuất trên mọi thiết bị, và các terminal mở trong những phiên đó sẽ đóng. Hãy đăng nhập lại bằng mật khẩu mới: trang đăng nhập cho biết bao nhiêu khóa API đã bị thu hồi.

## Nhật ký hoạt động {#activity-log}

**Tài khoản** → **Hoạt động gần đây** hiện 100 mục mới nhất, gồm thời gian, hành động, người dùng, địa chỉ IP và chi tiết. Chọn **Tất cả** hoặc chỉ **Lỗi**, và gõ vào ô lọc để tìm. Đầu trang hiện lần đăng nhập gần nhất và số lần đăng nhập lỗi có trong nhật ký.

Nhật ký ghi lại:

- đăng nhập, đăng xuất và đăng nhập thất bại, kèm lý do (sai tên đăng nhập hoặc mật khẩu, hoặc sai mã 2FA);
- đổi mật khẩu, đặt lại mật khẩu từ dòng lệnh, bật hoặc tắt 2FA;
- các thay đổi làm trong panel: website, chứng chỉ, cơ sở dữ liệu, tệp tin, sao lưu, cron job, dịch vụ, luật tường lửa, cài đặt SSH và SSH key, phần mềm và Docker;
- mở và đóng terminal, kèm thời gian đã mở;
- khởi động lại panel và khởi động lại máy chủ.

Các lần tự động gia hạn chứng chỉ được ghi với người dùng `system`. Nhật ký được giữ 90 ngày. Mỗi mục cũng được ghi vào log dịch vụ của panel, xem bằng `journalctl -u nefo`. fail2ban đọc các lần đăng nhập thất bại từ đây.

## Tường lửa (ufw) {#firewall-ufw}

Nefo quản lý tường lửa của máy chủ bằng ufw. Vào **Tường lửa & SSH** → **Tường lửa (ufw)**.

Nếu trang báo máy chủ chưa cài ufw, hãy cài trên máy chủ. Panel không tự cài ufw:

```sh
apt install ufw
```

### Bật tường lửa {#turn-on-the-firewall}

1. Chọn **Bật tường lửa** và xác nhận.
2. Panel mở cổng SSH (ghi chú `SSH`) và cổng của panel (ghi chú `Nefo`) trước. Nếu đã cài web server, panel mở thêm cổng 80 và 443 cho website (ghi chú `Websites`), và cổng 443/UDP khi OpenLiteSpeed trả lời HTTP/3. [Cổng của công cụ database](./databases#tools-port) nhận các luật của cổng panel (ghi chú `Nefo DB tools`). Sau đó panel mới bật ufw. Panel vẫn thêm các luật này kể cả khi bạn đã thêm luật cho một trong các cổng đó lúc tường lửa còn tắt, ví dụ luật chỉ cho địa chỉ của bạn, để việc bật tường lửa không bao giờ khóa bạn ở ngoài. Muốn chỉ giữ luật của bạn, hãy xóa luật cho mọi nơi sau khi bật (xem cuối mục [Những gì tường lửa từ chối](#what-the-firewall-refuses)).

Bạn có thể [thêm luật](#add-a-rule) trước khi bật tường lửa, ví dụ cho một cổng mà chương trình khác trên máy chủ cần. Khi tường lửa còn tắt, trang hiện các luật này bên dưới nút **Bật tường lửa** dưới dạng lệnh ufw, như `ufw allow 8080/tcp`, ở cột **Luật (lệnh ufw)**, mỗi cặp luật IPv4 và IPv6 chỉ hiện một lần. Các luật có hiệu lực khi bạn bật tường lửa. ufw chỉ đánh số luật khi đang bật, nên muốn xóa một luật trong số đó, hãy bật tường lửa trước.

Mọi cổng vào khác đều bị đóng, trừ khi có luật cho phép. Nếu sau này bạn cài web server khi tường lửa đang bật, Nefo mở cổng 80 và 443 ngay lúc cài.

Nếu nhà cung cấp VPS có tường lửa cloud (security group), hãy mở cùng các cổng đó ở đấy. Nefo không đổi được tường lửa cloud.

### Thêm luật {#add-a-rule}

1. Chọn **Thêm luật**.
2. Chọn **Cho phép** hoặc **Chặn**.
3. Ở ô **Cổng, ví dụ 8080**, nhập một cổng hoặc một dải như `6000:6010`.
4. Chọn **Giao thức**: TCP, UDP hoặc TCP + UDP. Dải cổng cần một giao thức: nếu chọn TCP + UDP thì dải sẽ dùng TCP.
5. Ở ô **Từ**, nhập một địa chỉ IP hoặc dải mạng như `198.51.100.0/24`. Để trống nếu luật áp dụng cho mọi nơi.
6. Có thể thêm **Ghi chú**, tối đa 60 ký tự, không có dấu nháy.
7. Chọn **Thêm**.

Phía trên danh sách luật có hiện IP của bạn, tiện khi chỉ muốn mở một cổng cho riêng mình.

ufw xét các luật từ trên xuống và dùng luật đầu tiên khớp. Luật **Chặn** có địa chỉ ở ô **Từ** được đặt lên đầu danh sách, nên vẫn có tác dụng với cổng mà một luật phía dưới cho mọi nơi truy cập. Các luật khác được thêm vào cuối.

::: tip
Muốn chặn một địa chỉ khỏi riêng một website, hãy dùng mục **Chặn truy cập** của website đó (xem bên dưới).
:::

Danh sách cũng hiện các luật bạn thêm bằng ufw trên dòng lệnh. **Giới hạn** cho phép cổng, nhưng tạm từ chối địa chỉ nào mở 6 kết nối trong 30 giây (`ufw limit`). **Từ chối** chặn như **Chặn**, nhưng báo ngay cho phía bên kia.

### Xóa luật {#delete-a-rule}

Chọn biểu tượng thùng rác ở cuối dòng của luật và xác nhận. Nếu danh sách luật đã thay đổi kể từ lúc bạn mở trang, panel sẽ từ chối và yêu cầu tải lại trang, để không bao giờ xóa nhầm luật.

### Những gì tường lửa từ chối {#what-the-firewall-refuses}

Các chốt chặn sau giúp bạn không tự khóa mình ở ngoài:

- Luật cho phép cổng SSH hoặc cổng của panel có nhãn **được bảo vệ** khi đó là đường vào cuối cùng từ địa chỉ bạn đang dùng (hiện phía trên danh sách), và không xóa được ở đây. Khi một luật khác cũng cho địa chỉ của bạn vào, luật đó xóa được.
- Luật **Chặn** cổng SSH hoặc cổng của panel mà để trống ô **Từ** sẽ bị từ chối. Luật **Chặn** cho một địa chỉ hoặc một dải mạng thì được phép.
- Các luật cho cổng của công cụ database có ghi chú `Nefo DB tools` đi theo luật của cổng panel: khi bạn thêm hoặc xóa một luật cho cổng của panel, panel làm tương tự cho cổng của công cụ database. Chúng hiển thị **phpMyAdmin · Adminer** và **được bảo vệ**, và không thể xóa riêng.

Muốn chỉ địa chỉ của bạn vào được panel: thêm luật **Cho phép** cho cổng của panel với địa chỉ của bạn ở ô **Từ**, rồi xóa luật cho cổng đó từ mọi nơi (và bản IPv6 của nó). Nếu sau này địa chỉ của bạn đổi, hãy dùng console web của nhà cung cấp để chạy `ufw allow <port>/tcp`.

Luật cho truy cập cơ sở dữ liệu từ xa (cổng 3306 cho MariaDB và MySQL; với PostgreSQL là cổng của cluster, mặc định 5432) được thêm và xóa từ trang **Cơ sở dữ liệu**. Hãy sửa chúng ở đó. Xem [Cơ sở dữ liệu](./databases#allow-remote-access) và [PostgreSQL](./postgresql#postgresql-remote-access).

## Chống dò mật khẩu (fail2ban) {#brute-force-protection-fail2ban}

fail2ban chặn các địa chỉ đăng nhập sai liên tục vào SSH và vào panel. Các [jail cho website](#website-jails) của nó còn chặn được những địa chỉ tấn công website của bạn.

### Cài fail2ban {#install-fail2ban}

1. Vào **Tường lửa & SSH** → **Chống dò mật khẩu (fail2ban)**.
2. Chọn **Cài fail2ban**. Việc cài đặt chạy nền, có log trực tiếp.

Nefo tạo hai jail trong `/etc/fail2ban/jail.d/panel.conf`:

| Jail | Theo dõi | Chặn khi | Thời gian chặn |
|---|---|---|---|
| `sshd` | đăng nhập SSH, kể cả SFTP | sai 5 lần trong 10 phút | 1 giờ |
| `panel` | lần đăng nhập panel thất bại, hoặc bị giới hạn đăng nhập từ chối | 10 lần trong 10 phút | 1 giờ |

Địa chỉ bị chặn sẽ không vào được cổng mà jail đó bảo vệ. Giới hạn đăng nhập riêng của panel (sai 5 lần trong 15 phút) có tác dụng trước. Địa chỉ nào vẫn cố thử trong lúc bị khóa sẽ bị jail `panel` chặn hẳn ở tường lửa, trên cổng của panel và cổng của công cụ database.

Panel tự ghi lại file này và bộ lọc của nó trong `/etc/fail2ban/filter.d/panel.conf`, nên đừng sửa bằng tay. Khi bạn đổi cổng SSH, jail `sshd` cũng chuyển theo.

Trên máy chủ không có lệnh `iptables`, như Debian 12 không cài ufw, cách chặn mặc định của fail2ban sẽ thất bại mà không báo gì. Khi đó Nefo cho các jail chặn bằng nftables (`banaction = nftables-multiport` trong file này); nơi có `iptables`, lựa chọn của hệ thống được giữ nguyên. Panel kiểm tra điều này mỗi lần ghi file: khi panel khởi động (kể cả sau khi cập nhật), mỗi giờ, và khi bạn đổi cổng SSH hoặc jail cho website.

### Xem và bỏ chặn địa chỉ {#see-and-unblock-addresses}

Bảng liệt kê từng **Dịch vụ được bảo vệ**, số **Lần sai gần đây** và các địa chỉ **Đang bị chặn**, kèm tổng số lần đã chặn. Để bỏ chặn một địa chỉ, chọn **Bỏ chặn** bên cạnh nó.

Nếu fail2ban đã cài nhưng đang dừng, hãy bật nó ở trang **Dịch vụ**.

::: tip
Nếu bạn tự chặn mình khỏi SSH, hãy đăng nhập panel từ mạng hiện tại và chọn **Bỏ chặn**. Bạn cũng có thể chạy `fail2ban-client set sshd unbanip 203.0.113.10` trong **Terminal** của panel.
:::

### Jail cho website {#website-jails}

Thẻ **Jail cho website**, bên dưới bảng, thêm ba jail đọc nhật ký truy cập của các website và chặn những địa chỉ tấn công chúng, chỉ trên cổng 80 và 443, cả TCP lẫn UDP (HTTP/3). Địa chỉ bị chặn vẫn vào được SSH và panel. Jail nào cũng tắt cho đến khi bạn bật.

| Jail | Đếm gì | Mặc định |
|---|---|---|
| **Đăng nhập WordPress** (`nefo-wordpress`) | Request POST tới `wp-login.php` và `xmlrpc.php` được trả lời bằng 200. Khi sai mật khẩu, WordPress hiện lại form (200); khi đúng mật khẩu, nó chuyển hướng (302), và lần đó không bị đếm. Một request tới `xmlrpc.php` có thể thử hàng trăm mật khẩu. | 10 lần trong 10 phút, chặn 60 phút |
| **Công cụ dò lỗ hổng** (`nefo-scan`) | Request tới những file chỉ kẻ tấn công mới tìm, dù được trả lời thế nào: `.env`, `.git/`, `.svn/`, `.hg/`, `.DS_Store`, `.aws/`, `.ssh/`, `.htpasswd`, bản sao của `wp-config.php`, file nén sao lưu như `backup.zip` hay `database.sql`, `eval-stdin.php` và `phpunit/`. Cả request tới file PHP không tồn tại (404). Các lỗi 404 khác, như thiếu một ảnh, không bị đếm. | 8 lần trong 10 phút, 60 phút |
| **Bảo vệ bằng mật khẩu** (`nefo-auth`) | Sai tên đăng nhập hoặc mật khẩu trên website có [bảo vệ bằng mật khẩu](./websites#suspend-redirect-or-password-protect-a-website), hoặc trên thư mục được file `.htaccess` bảo vệ (HTTP 401 kèm tên đăng nhập). Request đầu tiên của trình duyệt chưa kèm tên đăng nhập nên không bị đếm. | 10 lần trong 10 phút, 60 phút |

Để bật:

1. Vào **Tường lửa & SSH** → **Chống dò mật khẩu (fail2ban)**. Máy chủ phải đã cài fail2ban.
2. Ở **Jail cho website**, bật các jail bạn muốn.
3. Với mỗi jail, đặt **Số lần thử**, **Trong vòng (phút)** và **Chặn trong (phút)**, hoặc chọn **Giá trị mặc định**. Số lần thử từ 1 đến 1000, khoảng thời gian tính từ 1 đến 1440 phút, và thời gian chặn từ 1 đến 43200 phút (30 ngày).
4. Với **Đăng nhập WordPress**, mục **Tính cả các yêu cầu tới xmlrpc.php** được bật sẵn. Hãy bỏ chọn nếu bạn dùng Jetpack hoặc ứng dụng WordPress trên điện thoại: chúng đăng nhập qua `xmlrpc.php`. Khi đó jail chỉ đếm `wp-login.php`.
5. Nếu muốn, liệt kê các địa chỉ ở **Không bao giờ chặn** (xem bên dưới).
6. Chọn **Lưu**.

Các jail đọc nhật ký truy cập của mọi website, ví dụ `example.com.access.log`, trên cả Nginx, Apache lẫn OpenLiteSpeed. Khi bạn thêm hoặc xóa website, các jail cập nhật theo trong vòng một phút. Khi một jail chặn một địa chỉ, địa chỉ đó hiện trong bảng phía trên, dưới tên của jail, và **Bỏ chặn** hoạt động như với các jail khác.

Nếu fail2ban được cài từ một phiên bản panel cũ hơn và máy chủ không có lệnh `nft`, panel sẽ cài nftables khi bạn lưu, có log trực tiếp, vì trên các bản Debian và Ubuntu hiện nay fail2ban cần nó để chặn.

Nefo ghi các jail vào `/etc/fail2ban/jail.d/nefo-web.conf` và bộ lọc của chúng vào `/etc/fail2ban/filter.d/nefo-wordpress.conf`, `nefo-scan.conf` và `nefo-auth.conf`, và xóa các file này khi mọi jail đều tắt. Đừng sửa chúng bằng tay.

#### Không bao giờ chặn {#never-block}

**Không bao giờ chặn** nhận tối đa 50 địa chỉ hoặc dải mạng, mỗi dòng một mục, ví dụ `203.0.113.7` hoặc `198.51.100.0/24`, không dải nào rộng hơn /8 với IPv4 hay /16 với IPv6. Không jail nào chặn chúng, kể cả `sshd` và `panel`: panel ghi chúng thành `ignoreip` của fail2ban trong cả hai file. Địa chỉ của chính máy chủ, loopback và địa chỉ của Cloudflare cũng không bao giờ bị chặn.

Thẻ hiện địa chỉ của bạn. Khi địa chỉ đó chưa có trong danh sách, thẻ sẽ báo: chọn **Thêm địa chỉ của tôi (…)** để thêm vào. Hãy làm vậy nếu bạn kiểm tra website bằng công cụ dò quét, hoặc nếu dùng chung mạng với người khác: jail không bao giờ chặn địa chỉ có trong danh sách, nên các lần tự kiểm tra không thể khóa bạn khỏi website của mình.

#### Website đứng sau Cloudflare {#website-jails-behind-cloudflare}

Khi khách của một website đi qua proxy của Cloudflare, request tới máy chủ từ địa chỉ của Cloudflare, vốn không bao giờ bị chặn, nên tường lửa của máy chủ không chặn được những khách đó. Thẻ liệt kê các website này: những website bật **Khách vào qua proxy của Cloudflare**, và những website có các request cuối cùng trong nhật ký truy cập đến từ địa chỉ của Cloudflare. Với các website đó, hãy dùng quy tắc tường lửa của chính Cloudflare.

#### Chi phí của các jail cho website {#website-jails-cost}

Không có chương trình nào chạy thêm: các jail chạy bên trong fail2ban, vốn đã chạy sẵn. fail2ban xem mỗi nhật ký truy cập mỗi giây một lần và chỉ đọc các dòng mới. Khi thử với 61 nhật ký truy cập và các website không có khách, toàn bộ fail2ban dùng khoảng 1,2% của một nhân CPU (0,8% với một nhật ký), và bộ nhớ của nó tăng chưa tới 1 MB. Website càng đông khách thì fail2ban càng phải đọc nhiều dòng.

## Cài đặt SSH {#ssh-settings}

Vào **Tường lửa & SSH** → **SSH**.

| Cài đặt | Lựa chọn |
|---|---|
| **Cổng** | từ 1 đến 65535 |
| **Đăng nhập root** | **Chỉ bằng SSH key (khuyên dùng)**, **Bằng key hoặc mật khẩu**, **Không cho phép** |
| **Cho phép đăng nhập bằng mật khẩu** | bật hoặc tắt, cho mọi tài khoản |

Chọn **Lưu**. Panel ghi cài đặt vào `/etc/ssh/sshd_config.d/00-panel.conf`, file này được ưu tiên hơn các file cài đặt SSH khác. Panel cũng tắt kiểu đăng nhập keyboard-interactive. Trước khi khởi động lại SSH, panel kiểm tra cài đặt mới bằng `sshd -t`. Nếu kiểm tra thất bại, file cũ được trả lại và không có gì thay đổi.

::: warning
Sau khi lưu, hãy giữ phiên SSH hiện tại. Mở một kết nối mới và kiểm tra là đăng nhập được rồi mới đóng phiên cũ.
:::

### Những gì cài đặt SSH từ chối {#what-the-ssh-settings-refuse}

- Cài đặt khiến không ai đăng nhập SSH được nữa. Ví dụ: tắt đăng nhập bằng mật khẩu khi chưa tài khoản nào có SSH key; đặt đăng nhập root **Chỉ bằng SSH key** khi root chưa có key; hoặc root **Không cho phép** khi không tài khoản nào khác đăng nhập được.
- Cổng đã có chủ: cổng của panel, 80, 443, hoặc bất kỳ cổng nào đang có chương trình khác dùng.
- Đổi cổng khi SSH được khởi động bằng socket của systemd. Khi đó trang hiện nhãn **kích hoạt qua socket** và ô cổng bị khóa. Hãy đổi cổng bằng dòng lệnh.

Để biết còn ai đăng nhập được hay không, panel xét root và các tài khoản người dùng (UID từ 1000 trở lên) có shell đăng nhập: key trong `~/.ssh/authorized_keys` (hoặc các file đặt bằng `AuthorizedKeysFile`), mật khẩu, cùng `AllowUsers`, `DenyUsers`, `AllowGroups` và `DenyGroups`. Panel không đọc các khối `Match`. Trang liệt kê những ai đang đăng nhập được và bằng cách nào (key hoặc mật khẩu). Khi root chưa có key, trang cũng hiện cảnh báo kèm nút **Thêm key** (xem [SSH key](#ssh-keys)).

Không thể dừng SSH ở trang **Dịch vụ**, chỉ khởi động lại hoặc nạp lại được.

::: warning
Nếu đặt đăng nhập root là **Không cho phép**, bạn cần một tài khoản khác dùng được `sudo`, nếu không bạn vào được SSH nhưng không quản trị được máy chủ. Nefo không tạo tài khoản đó, và không kiểm tra nó có dùng được `sudo` hay không.
:::

### Đổi cổng SSH {#change-the-ssh-port}

1. Nhập **Cổng** mới, chọn **Lưu** và xác nhận.
2. Nếu tường lửa đang bật, panel mở cổng mới (ghi chú `SSH`) trước khi chuyển SSH sang đó. Nếu đã cài fail2ban, jail `sshd` cũng chuyển sang cổng mới.
3. Nếu nhà cung cấp VPS có tường lửa cloud, hãy mở cổng mới ở đó.
4. Thử một kết nối mới, ví dụ `ssh -p 2222 root@203.0.113.10`.
5. Luật tường lửa cho cổng cũ vẫn còn và không còn được bảo vệ. Khi cổng mới đã chạy ổn, hãy xóa luật đó ở **Tường lửa (ufw)**.

Tài khoản SFTP của các website cũng kết nối qua cổng này.

### SSH key {#ssh-keys}

Mục **SSH key**, bên dưới cài đặt SSH, liệt kê public key của root và của các tài khoản người dùng (UID từ 1000 trở lên, có shell đăng nhập), nhóm theo tài khoản. Nefo đọc chúng từ `~/.ssh/authorized_keys`, hoặc từ các file đặt bằng `AuthorizedKeysFile`. Mỗi key hiện loại và kích thước (như `ed25519` hoặc `rsa 4096`), ghi chú, fingerprint SHA256, và các tùy chọn nếu có, như `from="…"` hoặc `command="…"`. Key DSA, hoặc key RSA dưới 2048 bit, được đánh dấu **yếu**: OpenSSH hiện nay từ chối chúng. Hãy thêm một key mới, rồi xóa key yếu.

Tài khoản SFTP của website không có trong danh sách này: key của chúng nằm trong cài đặt SFTP của từng website.

#### Thêm key {#add-a-key}

1. Trên máy của bạn, tạo một cặp key nếu chưa có. Lệnh này chạy giống hệt trong PowerShell trên Windows 10 trở lên:
   ```sh
   ssh-keygen -t ed25519
   ```
   Private key được lưu vào `~/.ssh/id_ed25519` và ở lại trên máy của bạn. Public key được lưu vào `~/.ssh/id_ed25519.pub`.
2. In public key ra và sao chép nguyên dòng, bắt đầu bằng `ssh-ed25519`:
   ```sh
   cat ~/.ssh/id_ed25519.pub
   ```
3. Trong panel, ở mục **SSH key**, chọn **Thêm key**.
4. Chọn **Tài khoản**, dán dòng đó vào ô **Public key** rồi chọn **Thêm key**.
5. Thử bằng một terminal mới, ví dụ `ssh root@203.0.113.10`.

Nefo thêm key vào cuối file `~/.ssh/authorized_keys` của tài khoản. Nếu thư mục hoặc file chưa có, panel tạo chúng, thuộc về tài khoản đó, với quyền 700 và 600. Panel từ chối:

- private key, ví dụ key bắt đầu bằng `-----BEGIN OPENSSH PRIVATE KEY-----`. Nếu lỡ dán private key vào đâu đó, hãy tạo cặp key mới;
- nhiều hơn một dòng. Với PuTTYgen, hãy sao chép ô **Public key for pasting into OpenSSH authorized_keys file**;
- key DSA, và key RSA dưới 2048 bit;
- key mà tài khoản đã có;
- file `authorized_keys` hoặc thư mục `.ssh` là liên kết tượng trưng, hoặc không phải file hay thư mục thường. Tài khoản đó có thể trỏ nó tới một file khác của máy chủ, nên Nefo không đọc và không sửa nó.

#### Xóa key {#remove-a-key}

Chọn biểu tượng thùng rác cạnh key và xác nhận. Hộp xác nhận ghi rõ key theo loại, fingerprint và ghi chú. Nếu thiếu key này mà với cài đặt hiện tại không ai đăng nhập SSH được nữa, panel sẽ từ chối: hãy thêm key khác trước, hoặc cho phép đăng nhập bằng mật khẩu.

Việc thêm và xóa key được ghi vào nhật ký hoạt động, kèm tài khoản và fingerprint của key.

### Tắt đăng nhập bằng mật khẩu {#turn-off-password-sign-in}

1. Ở mục [SSH key](#ssh-keys), thêm public key của bạn cho root, hoặc cho tài khoản bạn dùng để đăng nhập.
2. Mở một terminal mới và đăng nhập bằng key. Nếu SSH hỏi mật khẩu thì key chưa được dùng: hãy kiểm tra là bạn đã thêm nó cho đúng tài khoản bạn đăng nhập.
3. Tắt **Cho phép đăng nhập bằng mật khẩu** rồi chọn **Lưu**. Nếu chưa ai có key, panel sẽ từ chối (xem [Những gì cài đặt SSH từ chối](#what-the-ssh-settings-refuse)).
4. Giữ phiên hiện tại, và thử lại một kết nối mới trước khi đóng nó.

Tài khoản SFTP của website vẫn giữ cách đăng nhập riêng (mật khẩu hoặc key), kể cả khi SSH đã tắt đăng nhập bằng mật khẩu.

Khi root còn đăng nhập được bằng mật khẩu, panel coi "Root đăng nhập SSH bằng mật khẩu" là vấn đề nghiêm trọng.

## Chặn quốc gia cho toàn máy chủ {#server-country-blocking}

Tính năng chặn quốc gia ở trang **Tường lửa & SSH** từ chối kết nối mới từ các quốc gia bạn chọn, trên mọi cổng hoặc trên các cổng bạn chọn, cho toàn máy chủ. Tường lửa của nhân (nftables) bỏ các kết nối này trước khi chúng tới bất kỳ chương trình nào: SSH, panel, mail, các cổng Docker mở ra ngoài, một game server. Muốn chặn quốc gia cho riêng một website, hãy dùng [chặn quốc gia](./website-protection) của chính website đó.

1. Vào **Tường lửa & SSH** → **Chặn quốc gia**.
2. Chọn **Chặn các quốc gia bên dưới** hoặc **Chỉ cho phép các quốc gia bên dưới**.
3. Thêm quốc gia: gõ tên quốc gia hoặc mã hai chữ cái của nó, rồi bấm vào quốc gia đó. Bạn chọn được tối đa 100 quốc gia.
4. Chọn **Cổng**: **Tất cả các cổng**, hoặc một hay nhiều mục trong **SSH (cổng …)**, **Panel và công cụ cơ sở dữ liệu (cổng …)**, **Website (cổng 80 và 443)** và **Cổng khác**, ví dụ `8080, 3000-3010, 51820/udp` (là TCP trừ khi bạn thêm `/udp`).
5. Nếu muốn, liệt kê các địa chỉ ở **Không bao giờ chặn**, mỗi dòng một mục, ví dụ dải mạng của văn phòng bạn.
6. Chọn **Kiểm tra**. Lần đầu, panel tải cơ sở dữ liệu quốc gia (khoảng 5 MB) từ db-ip.com. Kết quả cho biết các quy tắc chứa bao nhiêu dải địa chỉ và chiếm bao nhiêu bộ nhớ của nhân, địa chỉ của bạn và quốc gia của nó, cùng những ai đang kết nối (xem bên dưới).
7. Chọn **Lưu** và xác nhận.

**Tất cả các cổng** gồm mọi cổng TCP và các cổng UDP nằm dưới dải cổng tạm (ephemeral) của máy chủ (thường là dưới 32768): các cổng UDP cao hơn mang câu trả lời cho các truy vấn của chính máy chủ, như DNS. **Website (cổng 80 và 443)** gồm cả TCP và UDP (HTTP/3). Nếu một [chuyển tiếp cổng](#port-forwarding) trỏ tới cổng bạn đã chọn, cổng bên ngoài của chuyển tiếp đó cũng được áp dụng.

Muốn tắt, chọn **Tắt** rồi chọn **Lưu**.

### Những gì chặn quốc gia từ chối {#what-country-blocking-refuses}

- Cài đặt khiến địa chỉ của chính bạn bị từ chối trên SSH, panel hoặc công cụ database sẽ bị từ chối, để bạn không tự khóa mình ở ngoài. Hãy thêm địa chỉ của bạn vào **Không bao giờ chặn** trước (**Thêm địa chỉ của tôi (…)**), hoặc bỏ các cổng đó ra.
- Trước khi bạn lưu, **Kiểm tra** liệt kê ở mục **Đang kết nối** mọi địa chỉ đang kết nối tới SSH, panel hoặc công cụ database, kèm quốc gia của nó và cho biết kết nối tiếp theo của nó sẽ **bị từ chối** hay **được vào**. Các kết nối đang mở vẫn giữ nguyên.
- Tối đa 200.000 dải địa chỉ. Chặn nhiều quốc gia lớn có thể vượt quá con số này: hãy chọn ít quốc gia hơn, hoặc chỉ cho phép các quốc gia bạn cần.

### Những gì không bao giờ bị chặn {#server-country-never-blocked}

- Các kết nối đang mở: chỉ kết nối mới bị từ chối (gói tin đầu tiên của một kết nối TCP, và UDP tới các cổng dưới dải cổng tạm).
- Kết nối của chính máy chủ tới các quốc gia này, như cập nhật, webhook và sao lưu, cùng các câu trả lời của chúng.
- Loopback, địa chỉ nội bộ và các địa chỉ dành riêng khác (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`, v.v.).
- Các địa chỉ và dải mạng trong **Không bao giờ chặn**.

Khách đến qua Cloudflare hoặc một proxy khác kết nối từ địa chỉ của proxy. Với các website đó, hãy chặn quốc gia trên Cloudflare hoặc bằng tính năng chặn quốc gia riêng của website.

### Cách hoạt động và chi phí {#server-country-cost}

Các quy tắc là một bảng nftables riêng, `inet nefo_country`, chứa các dải địa chỉ của các quốc gia trong các set cho IPv4 và IPv6, và được kiểm tra trước Docker và ufw. Chúng chiếm khoảng 150 byte bộ nhớ của nhân cho mỗi dải địa chỉ: dưới 1 MB với đa số quốc gia, khoảng 15 MB với Hoa Kỳ, quốc gia có nhiều dải nhất. Việc so một kết nối với các set gần như không tốn CPU, và lúc bình thường không có chương trình nào chạy.

Nefo lưu các quy tắc trong `/var/lib/nefo/firewall/country-block.nft`. Một unit systemd nhỏ, `nefo-country-block.service`, nạp chúng mỗi lần khởi động máy, trước khi mạng bật, rồi thoát. Việc nạp lại ufw không đụng tới chúng. Dữ liệu quốc gia lấy từ cùng cơ sở dữ liệu DB-IP mà tính năng chặn quốc gia của website dùng, và được làm mới mỗi tháng: panel nạp lại các quy tắc khi có bản mới, và khi bạn đổi cổng SSH. Tab hiện **Đang bật** và số kết nối đã bị từ chối kể từ khi nạp quy tắc.

## Chuyển tiếp cổng {#port-forwarding}

Chuyển tiếp cổng chuyển các kết nối tới một cổng của máy chủ này sang một cổng khác của chính máy chủ này (ví dụ 2222 sang 22), hoặc sang cổng của một máy khác (ví dụ 8443 sang 10.0.0.5:443). Tính năng này cần ufw.

1. Vào **Tường lửa & SSH** → **Chuyển tiếp cổng**.
2. Chọn **Thêm chuyển tiếp**.
3. Chọn **Giao thức**: TCP hoặc UDP.
4. Ở ô **Cổng trên máy chủ này**, nhập cổng nhận kết nối.
5. Ở **Chuyển tới**, chọn **Một cổng của máy chủ này**, hoặc **Một máy khác** rồi nhập **Địa chỉ IPv4 của máy đó**.
6. Ở ô **Cổng của nó**, nhập cổng đích.
7. Có thể thêm **Ghi chú**, tối đa 60 ký tự, không có dấu nháy.
8. Chọn **Thêm**. Nếu panel hiện cảnh báo, hãy đọc rồi chọn **Vẫn thêm** để tiếp tục.

Các chuyển tiếp có hiệu lực khi tường lửa đang bật. Nếu tường lửa đang tắt, trang sẽ báo: chúng bắt đầu chạy khi bạn bật tường lửa.

Cổng đích vẫn đóng với kết nối trực tiếp: chỉ những kết nối đi qua chuyển tiếp mới được vào. Chuyển tiếp tới máy chủ này dùng được với IPv4 và IPv6, chuyển tiếp tới máy khác thì chỉ với IPv4. Để xóa một chuyển tiếp, chọn biểu tượng thùng rác ở dòng của nó và xác nhận.

### Những gì chuyển tiếp cổng từ chối {#what-port-forwarding-refuses}

- Không chuyển tiếp được chính cổng của SSH, panel và công cụ database, và cổng của panel và công cụ database không thể làm cổng đích: chỉ tường lửa quyết định ai vào được các cổng đó.
- Cổng đang có chương trình trên máy chủ dùng, hoặc cổng đã được chuyển tiếp.
- Chương trình chỉ lắng nghe trên `127.0.0.1`: chuyển tiếp không tới được nó. Hãy cho nó lắng nghe trên mọi địa chỉ (`0.0.0.0`).
- Máy khác theo địa chỉ IPv6, hoặc theo địa chỉ loopback, link-local hay multicast.
- Hơn 50 chuyển tiếp.

Panel cảnh báo và yêu cầu bạn xác nhận bằng **Vẫn thêm** khi:

- tường lửa không cho mọi người vào cổng đích, nhưng qua chuyển tiếp thì ai cũng vào được;
- đích là một dịch vụ hiếm khi nên mở ra internet, như MySQL/MariaDB (3306), PostgreSQL (5432), Redis (6379), Memcached (11211), MongoDB (27017), Elasticsearch (9200) hoặc PHP-FPM (9000);
- đích là SSH: việc này mở SSH trên thêm một cổng (fail2ban và chặn quốc gia vẫn áp dụng cho cổng đó);
- hiện không có chương trình nào lắng nghe trên cổng đích;
- đích là một máy khác: chuyển tiếp IPv4 được bật, và máy đó thấy mọi kết nối đến từ địa chỉ của máy chủ này.

### Cách hoạt động {#how-port-forwarding-works}

Các quy tắc nằm trong ufw. Nefo thêm một khối có đánh dấu vào `/etc/ufw/after.init`, file mà ufw chạy mỗi lần khởi động hoặc dừng. Khối này chạy `/etc/ufw/nefo-forward.init`, script nạp các quy tắc từ `/etc/ufw/nefo-forward.rules` và `/etc/ufw/nefo-forward6.rules`. Nhờ vậy các chuyển tiếp vẫn còn sau `ufw reload` và sau khi khởi động lại máy, và mất đi trong lúc ufw tắt. Đừng sửa các file này bằng tay.

Với chuyển tiếp tới máy khác, Nefo bật chuyển tiếp IPv4 trong `/etc/sysctl.d/60-nefo-forward.conf`. Khi chuyển tiếp cuối cùng loại này bị xóa, Nefo tắt lại tính năng đó nếu trước đó nó đang tắt và Docker, vốn cũng cần nó, không chạy. Khi chuyển tiếp cuối cùng bị xóa, `after.init` được trả lại y như cũ.

Lệnh chặn của fail2ban và chặn quốc gia vẫn áp dụng cho các kết nối được chuyển tiếp. Lúc bình thường, chuyển tiếp cổng không tốn gì: các quy tắc là một phần của tường lửa.

## Bảo mật website {#website-security}

Mỗi website có cài đặt bảo mật riêng. Vào **Website**, mở website bằng cách chọn tên của nó hoặc nút **Cài đặt**, rồi dùng các mục trong nhóm **Bảo mật**.

### Cổng mà website không được chiếm {#bind-filter}

Mã của mỗi website chạy bằng user Linux riêng, nhưng chương trình nào cũng được lắng nghe trên một cổng trống từ 1024 trở lên. Từ 0.27.0, bộ lọc cổng của Nefo giữ mã website tránh xa cổng của Redis, các cơ sở dữ liệu và ứng dụng của các website khác, những cổng mà nếu không có bộ lọc, một website bị hack có thể chiếm trong lúc các chương trình đó khởi động lại. PHP, cron job, job `at` và các lệnh Nefo chạy bằng user của một website không được lắng nghe trên cổng nào; website ứng dụng được lắng nghe trên cổng của chính nó, còn chương trình nền trên các cổng đã được cấp cho nó. Kết nối đi ra không bị ảnh hưởng, và root không bao giờ bị lọc. [Kiểm tra bảo mật](./security-check#bind-filter) cho biết khi bộ lọc không hoạt động trên máy chủ.

### Tường lửa ứng dụng web {#web-application-firewall}

Tường lửa ứng dụng web (WAF) là ModSecurity với bộ luật OWASP Core Rule Set, cả hai đều miễn phí và mã nguồn mở. Nó kiểm tra mọi request và chặn SQL injection, XSS, chèn file, công cụ dò quét và các kiểu tấn công phổ biến khác. WAF dùng được với Nginx, Apache và OpenLiteSpeed.

1. Cài một lần: **Phần mềm** → **Tường lửa web (ModSecurity)** → **Cài**. Các website vẫn tắt tường lửa cho đến khi bạn bật. Nếu bản phân phối không có module ModSecurity cho web server, thẻ sẽ báo như vậy và không cho cài: Ubuntu 22.04 không có module cho Nginx, trong khi Apache và OpenLiteSpeed vẫn dùng được trên đó, còn Nginx dùng được từ Ubuntu 24.04 trở lên.
2. Vào **Website** → (website) → **Tường lửa WAF**.
3. Chọn chế độ:
   - **Tắt**
   - **Chỉ phát hiện: ghi lại tấn công, không chặn**
   - **Chặn tấn công**: khách nhận HTTP 403.
4. Chọn **Lưu**.

Nên dùng chế độ chỉ phát hiện vài ngày trước, xem các sự kiện để tìm báo nhầm, rồi mới chuyển sang chặn. Website chạy WordPress hoặc dùng mẫu rewrite WordPress hay Drupal được tự áp ngoại lệ của bộ luật dành riêng cho các ứng dụng đó.

**Sự kiện tường lửa gần đây** liệt kê 50 request mới nhất bị bộ luật đánh dấu trên website này: thời gian, địa chỉ IP, request, các luật đã khớp, và request đó **đã chặn** hay chỉ **đã ghi**. Dữ liệu lấy từ `/var/log/panel-waf/audit.log`, file này được xoay vòng mỗi ngày và giữ 7 ngày.

Chỉ 13 MB đầu của mỗi request được kiểm tra, nên tải file lớn vẫn chạy bình thường. Nếu bạn gỡ WAF ở trang **Phần mềm**, mỗi website vẫn giữ chế độ đã chọn, và chế độ đó có tác dụng lại khi bạn cài lại.

### Giới hạn tốc độ và chặn địa chỉ {#rate-limit-and-blocked-addresses}

Vào **Website** → (website) → **Chặn truy cập**.

- **Giới hạn tốc độ (số request mỗi giây mỗi khách, 0 = tắt)**: chỉ tính request PHP và ứng dụng, không tính ảnh, CSS hay script. Cho phép dồn tối đa gấp năm lần giới hạn; vượt quá thì khách nhận HTTP 429. Mức 10 hợp với đa số website, tối đa là 1000. Chỉ Nginx có cài đặt này: với Apache và OpenLiteSpeed, ô này không hiện.
- **Địa chỉ IP bị chặn**: mỗi dòng một địa chỉ hoặc dải IPv4 hay IPv6, ví dụ `203.0.113.7` hoặc `198.51.100.0/24`, tối đa 200 cho mỗi website. Khách bị chặn nhận HTTP 403.

Chọn **Lưu**. Hai cài đặt này hoạt động độc lập, không cần tường lửa ứng dụng web, và dùng được với mọi loại website, kể cả website reverse proxy. Cùng mục này còn có **Bảo vệ bằng mật khẩu**, xem ở trang [Website](./websites#suspend-redirect-or-password-protect-a-website).

Khi đứng sau proxy của Cloudflare, mọi request đều đến từ địa chỉ của Cloudflare, nên địa chỉ của khách bị chặn không bao giờ khớp và giới hạn tốc độ tính chung cho mọi khách. Hãy bật **Khách vào qua proxy của Cloudflare** trong cùng tab này: xem [Khi đứng sau proxy của Cloudflare](./websites#behind-cloudflare-s-proxy).

### Quét mã độc {#malware-scan}

Trình quét tìm web shell, backdoor, mã ẩn và script bị chèn trong file của website. Nó không thay đổi gì cho đến khi bạn cách ly một file.

1. Vào **Website** → (website) → **Quét mã độc**.
2. Chọn **Quét ngay**. Việc quét chạy nền, có log trực tiếp.

Trình quét đọc thư mục của website, ví dụ `/var/www/example.com`. Nó bỏ qua thư mục `.git`, các file lớn hơn 5 MB, và không đi theo liên kết tượng trưng (symlink). Nó kiểm tra file PHP (cả mã PHP nằm trong file có đuôi khác), file JavaScript, HTML và ảnh.

| Phát hiện | Mức độ |
|---|---|
| Web shell đã biết | nghiêm trọng |
| Chạy mã do khách gửi lên | nghiêm trọng |
| Gọi hàm theo tên do khách gửi lên | nghiêm trọng |
| Chạy lệnh shell do khách gửi lên | nghiêm trọng |
| Chạy mã ẩn (đã mã hóa) | cao |
| Giải mã dữ liệu ẩn do khách gửi lên | cao |
| Tạo hàm từ dữ liệu khách gửi lên | cao |
| Trình tải file cho phép khách chọn nơi lưu | cao |
| Script bị chèn và làm rối | cao |
| Mã PHP giấu trong ảnh | cao |
| Chạy mã qua preg_replace /e | cần xem |
| Dữ liệu mã hóa dài kèm đoạn mã giải mã nó | cần xem |
| Chuỗi bị làm rối nặng kèm đoạn mã chạy nó | cần xem |
| File PHP trong thư mục uploads | cần xem |

Mỗi phát hiện hiện tên file, số dòng và một đoạn trích ngắn. File PHP trong thư mục uploads mà chỉ chứa chú thích, như file `index.php` "Silence is golden" của WordPress, sẽ không bị báo.

Panel giữ kết quả quét gần nhất của mỗi website. Muốn quét mọi website theo lịch, xem [Quét định kỳ mọi website](#scheduled-malware-scan).

### Cách ly và khôi phục {#quarantine-and-restore}

Chọn **Cách ly** bên cạnh một phát hiện để chuyển file ra khỏi website, vào `/var/lib/panel-quarantine`, thư mục chỉ root đọc được. Panel ghi lại chủ sở hữu và quyền của file.

Trong mục **File đã cách ly**:

- **Khôi phục** đưa file về chỗ cũ, với chủ sở hữu và quyền như trước. Thao tác bị từ chối nếu chỗ đó đã có file khác, hoặc thư mục không còn nữa.
- **Xóa** xóa vĩnh viễn file, sau khi bạn xác nhận.

Khi bạn xóa một website, các file đã cách ly của nó cũng bị xóa.

::: warning
Cách ly một file mà website cần, ví dụ file của plugin, có thể làm website lỗi. Hãy xem đoạn trích trước, và khôi phục file nếu đó là báo nhầm.
:::

### Quét bằng ClamAV {#scan-with-clamav}

ClamAV là bộ quét bổ sung, không bắt buộc.

1. Cài **Phần mềm diệt virus ClamAV** ở trang **Phần mềm**. Sau khi cài, cơ sở dữ liệu virus của nó tải về ở chế độ nền trong vài phút.
2. Ở mục **Quét mã độc**, đánh dấu **Quét thêm bằng ClamAV (chậm hơn, cần khoảng 1,4 GB RAM trống)** rồi chọn **Quét ngay**.

ClamAV cần khoảng 1,4 GB RAM trống trong lúc quét, nên hợp với máy chủ từ 2 GB trở lên. Nếu RAM trống ít hơn, panel bỏ qua ClamAV và ghi rõ trong kết quả. ClamAV chạy với mức ưu tiên CPU thấp nhất và bỏ qua file lớn hơn 25 MB. Phát hiện của ClamAV được xếp mức cao.

### Quét định kỳ mọi website {#scheduled-malware-scan}

Panel có thể quét tất cả website theo lịch và gửi cảnh báo khi tìm thấy file đáng ngờ mới. Tính năng này tắt cho đến khi bạn bật.

1. Vào **Website** → (website bất kỳ) → **Quét mã độc**. Thẻ **Quét định kỳ mọi website** giống nhau trên mọi website.
2. Bật **Quét mọi website theo lịch**.
3. Chọn **Tần suất**: **Hằng ngày** hoặc **Hằng tuần**, **Ngày** cho lần quét hằng tuần, và **Giờ (giờ máy chủ)**. Mặc định là hằng tuần, vào Chủ nhật lúc 03:00.
4. Giữ dấu chọn ở **Gửi cảnh báo khi tìm thấy file đáng ngờ mới (qua các kênh trong Cài đặt → Cảnh báo)** để nhận cảnh báo. Thiết lập các kênh ở [Cảnh báo](./mail-alerts).
5. Nếu đã cài ClamAV, bạn có thể chọn **Quét thêm bằng ClamAV (cần khoảng 1,4 GB bộ nhớ trống)**.
6. Chọn **Lưu**.

Lịch mới bắt đầu ở lần chạy kế tiếp, không chạy bù lần vừa qua. **Quét mọi website ngay** bắt đầu một lượt quét ngay lập tức.

Cách một lượt quét chạy:

- Lượt quét quét lần lượt từng website, với mức ưu tiên CPU và ổ đĩa thấp nhất (như `nice -n 19 ionice -c 3`), và cập nhật kết quả quét của từng website.
- Trước mỗi website, nó kiểm tra máy chủ có đang bận không: load average của phút vừa qua từ một trở lên trên mỗi CPU, hoặc còn dưới 150 MB RAM khả dụng. Nếu bận, nó chờ và kiểm tra lại mỗi phút. Sau 15 phút, nó tạm dừng, rồi thử lại mỗi giờ trong cùng ngày với các website chưa quét. Nếu hết ngày mà máy chủ vẫn bận, lượt quét dừng lại: cảnh báo liệt kê những gì đã phát hiện, và lượt quét sau bắt đầu vào giờ đã hẹn kế tiếp.
- Lượt quét bị cắt ngang vì panel khởi động lại sẽ tiếp tục ngay sau đó, trong cùng ngày.
- Phát hiện mới là những phát hiện mà lần quét trước của website không báo: một file mới, hoặc một file đã thay đổi kể từ lần đó. Cuối lượt quét, một cảnh báo liệt kê chúng (tối đa 30 file). Không có gì tự bị cách ly: hãy xem các phát hiện ở tab **Quét mã độc** của từng website rồi tự quyết định.

Thẻ hiện lần quét tới, tiến độ của lượt quét đang chạy, việc tạm dừng và lý do, và kết quả lượt quét gần nhất cùng các phát hiện mới. Mỗi lượt quét cũng được ghi vào [nhật ký hoạt động](#activity-log).

Việc quét tốn công đọc ổ đĩa và thời gian CPU trong lúc chạy, ở mức ưu tiên thấp nhất, và không tốn gì khi không chạy. Với ClamAV, nó còn cần khoảng 1,4 GB RAM trống trong lúc ClamAV quét.

### Chặn quốc gia và khóa file {#country-blocking-and-file-lock}

Mỗi website còn có **Chặn quốc gia**, để từ chối khách từ các quốc gia bạn liệt kê hoặc chỉ cho khách từ các quốc gia đó vào, và **Khóa file**, khiến code của website thành chỉ đọc đối với PHP và tài khoản SFTP của chính website, trừ những thư mục mà website phải ghi vào. Xem [Chặn quốc gia và khóa file](./website-protection).

## Lịch sử đăng nhập SSH {#ssh-sign-in-history}

Danh sách đăng nhập SSH và các lần thử thất bại nằm ở trang **Tiến trình**. Xem mục [Đăng nhập SSH](./system#ssh-sign-ins). Muốn nhận tin nhắn khi có người đăng nhập SSH hoặc đăng nhập panel, hoặc khi đăng nhập SSH thất bại liên tục, xem [Cảnh báo đăng nhập](./mail-alerts#sign-in-alerts).
