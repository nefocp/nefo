---
title: Nhật ký thay đổi
description: Mỗi bản phát hành của Nefo thay đổi những gì, từ mới nhất đến cũ nhất, và những điều cần biết trước khi cập nhật.
---

# Nhật ký thay đổi

Mọi bản phát hành của Nefo, bản mới nhất ở trên cùng, kèm những gì mới, những gì thay đổi, những gì đã sửa, và những điều cần biết trước khi cập nhật. Mỗi bản có liên kết tới trang của nó trên GitHub, nơi có chương trình cho amd64 và arm64, trình cài đặt, danh sách checksum và chữ ký. Cách cập nhật xem ở trang [Cập nhật](./docs/update).

::: warning Quay về bản cũ sau khi cập nhật
v0.21.0, v0.22.0, v0.23.0, v0.24.0, v0.25.0, v0.26.0, v0.27.0 và v0.28.0 đều đổi định dạng cơ sở dữ liệu của panel ở lần chạy đầu tiên. Sau đó, bản cũ hơn sẽ không chịu chạy với dữ liệu này nữa. Nếu muốn giữ đường lui, hãy chép thư mục `/var/lib/nefo` trước khi cập nhật, như hướng dẫn ở trang [Cập nhật](./docs/update#if-an-update-fails).
:::

## v0.28.0

Ngày 7/12/2026 · [Bản phát hành trên GitHub](https://github.com/nefocp/nefo/releases/tag/v0.28.0)

Thư mục được bảo vệ bằng mật khẩu và luật chuyển hướng cho từng website, mạng, volume và registry riêng của Docker, cùng cron job chạy vài giây một lần. File chứa các cron job giờ chỉ root đọc được. Hãy đọc phần **Trước khi cập nhật** trước.

**Mới**

- **Thư mục được bảo vệ bằng mật khẩu:** bảo vệ tối đa 20 thư mục của một website, như `/wp-admin/`, hoặc `/` cho cả website, mỗi thư mục tối đa 20 người dùng, trên Nginx, Apache và OpenLiteSpeed, với mọi loại website, kể cả website ứng dụng và reverse proxy. Tối đa 5 địa chỉ trong một thư mục có thể để mở: với `/wp-admin/`, panel đề nghị để mở `admin-ajax.php` của WordPress. Mật khẩu được hỏi trước khi bộ nhớ đệm trang, PHP, ứng dụng hay upstream trả lời. Xem [Thư mục được bảo vệ bằng mật khẩu](./docs/websites#password-protected-folders).
- **Luật chuyển hướng:** tối đa 100 luật cho mỗi website, chuyển một địa chỉ, hoặc một địa chỉ và mọi thứ bên dưới nó, sang một địa chỉ đầy đủ hoặc một đường dẫn của website, bằng mã 301, 302, 307 hoặc 308, trên mọi tên miền của website hoặc chỉ một tên miền, có hoặc không kèm chuỗi truy vấn. Web server tự trả lời các luật này, trước PHP, ứng dụng hay upstream, và trước mật khẩu của thư mục. Luật tạo vòng lặp, và luật cho bước xác thực Let's Encrypt hay webhook Git, đều bị từ chối. Xem [Luật chuyển hướng](./docs/websites#redirect-rules).
- Thư mục và luật đi theo khi bạn nhân bản website (luật nào đưa khách tới tên miền của website cũ thì sẽ đưa tới tên miền của bản sao), trong bản sao lưu của chính website từ bản này trở đi, và trong bản sao lưu **Thiết lập panel**.
- **Mạng Docker:** tạo mạng bridge, có thể kèm subnet và gateway của riêng bạn, hoặc mạng nội bộ mà container trong đó không ra được internet. Nối một container vào mạng, kèm alias, ngay khi nó đang chạy, ngắt nó ra, và xóa mạng không còn container nào dùng. Thẻ **Container** hiện các mạng của từng container. Xem [Mạng](./docs/docker#networks).
- **Volume Docker:** tạo và xóa volume, xem các container đang dùng chúng, đo dung lượng khi bạn yêu cầu (với mức ưu tiên thấp nhất), và xóa những volume không dùng mà bạn đánh dấu, trong một tác vụ. Volume của các dự án Compose và ứng dụng của panel không bao giờ nằm trong danh sách đó. Xem [Volume](./docs/docker#volumes).
- **Registry Docker riêng:** lưu và thử thông tin đăng nhập của tối đa 20 registry, như `ghcr.io`, registry của GitLab, registry của riêng bạn hay tài khoản Docker Hub của bạn. Panel dùng chúng mỗi khi tải image của registry đó: **Tải image**, **Chạy container**, các dự án Compose và **Kho ứng dụng**. Với mỗi lệnh, panel ghi chúng vào một thư mục tạm chỉ root đọc được rồi xóa đi sau đó: không bao giờ ghi vào `/root/.docker/config.json`, lên dòng lệnh hay vào log. Xem [Registry riêng](./docs/docker#private-registries).
- **Chuyển cả một máy chủ** giờ mang theo cả các mạng Docker bạn đã tạo và các registry riêng kèm thông tin đăng nhập. Xem [Chuyển cả một máy chủ](./docs/restore-new-server#move-a-whole-server).
- **Cron job vài giây một lần:** một job có thể chạy mỗi 5, 10, 15, 20 hoặc 30 giây, bằng một timer systemd của riêng nó. Hai lần chạy không bao giờ chồng lên nhau. Job chạy dưới user của nó, ghi vào cùng log như các job khác, và job của website cũng có bộ lọc cổng. Giữa hai lần chạy, không có gì chạy cho nó. Xem [Vài giây một lần](./docs/system#every-few-seconds).

**Bảo mật**

- `/etc/cron.d/panel` giờ chỉ root đọc được. Trước đây, user của một website đọc được lệnh của mọi cron job, kể cả token hay mật khẩu viết trong đó. Ở lần chạy đầu tiên, panel đổi quyền của file mà không ghi lại nội dung.
- **Kiểm tra bảo mật:** mục kiểm tra bộ lọc cổng giờ xét cả các cron job chạy vài giây một lần. Vẫn là 28 mục kiểm tra. Xem [Mã website và cổng của chương trình khác](./docs/security-check#bind-filter).

**Thay đổi**

- Mật khẩu website ở tab **Chặn truy cập** giờ là thư mục `/` trong **Bảo vệ bằng mật khẩu**, với cùng tên đăng nhập và mật khẩu.
- Mật khẩu mới của các thư mục được bảo vệ, và mật khẩu đặt trước một số ứng dụng trong Kho ứng dụng (như Stirling-PDF), được băm bằng bcrypt với cost 5, như `htpasswd -B`, thay vì 10. Trên Nginx và Apache, một request tới thư mục được bảo vệ mất khoảng 2 ms trong thử nghiệm của chúng tôi, thay vì khoảng 45 ms.
- `PUT /api/sites/{id}/access` để nguyên mật khẩu của website khi request không có `auth_user`. Trước đây, request thiếu trường này, như `{}`, sẽ xóa mật khẩu. Hãy gửi `"auth_user": ""` để xóa, hoặc dùng `/api/sites/{id}/protect`.
- Khôi phục bản sao lưu website tạo bởi bản này trở đi sẽ mang lại các thư mục được bảo vệ bằng mật khẩu và luật chuyển hướng của nó. Khôi phục vào một website đang có thì giữ nguyên thư mục và luật của chính website đó.
- Trên điện thoại, trang **Cron job** hiện mỗi job thành một thẻ thay vì một bảng phải cuộn ngang.

**Trước khi cập nhật**

- v0.28.0 đổi định dạng cơ sở dữ liệu của panel (xem cảnh báo ở trên).
- Mật khẩu của mỗi website trở thành thư mục `/` của nó, với cùng tên đăng nhập và mật khẩu. Bản cập nhật không thay đổi file nào của web server.
- Mật khẩu đặt trước bản này giữ mã băm cũ, chậm hơn: trên Nginx và Apache, mỗi request tới thư mục của nó tốn khoảng 45 ms CPU. Hãy đặt lại, kể cả đặt đúng mật khẩu cũ, để nó nhanh hơn.
- Script nào xóa mật khẩu website bằng `PUT /api/sites/{id}/access` giờ phải gửi `"auth_user": ""`.
- Ở lần chạy đầu tiên, `/etc/cron.d/panel` trở thành chỉ root đọc được: script của bạn mà đọc file này dưới user khác sẽ không đọc được nữa.

## v0.27.0

Ngày 7/12/2026 · [Bản phát hành trên GitHub](https://github.com/nefocp/nefo/releases/tag/v0.27.0)

Bản ghi DNS ở thêm tám nhà cung cấp, chuyển cả một máy chủ trong một tác vụ, đăng nhập WordPress từ panel, chặn quốc gia và chuyển tiếp cổng cho toàn máy chủ, jail fail2ban cho các website, database đã xóa được giữ một tuần, trang dung lượng đĩa và lịch sử giám sát tới 90 ngày. Mã website không còn lắng nghe được trên cổng của chương trình khác, còn ứng dụng và đích giờ chỉ nhận địa chỉ của chính khách truy cập. Hãy đọc mục **Trước khi cập nhật** trước.

**Mới**

- **DNS ở chín nhà cung cấp:** Cloudflare, DigitalOcean, Hetzner, Vultr, Akamai (Linode), Amazon Route 53, Porkbun, Namecheap và Gandi, với tối đa 20 tài khoản ở **Cài đặt** → **Nhà cung cấp DNS**. Trang **DNS** liệt kê các zone của mọi tài khoản, còn **Trỏ DNS về đây…**, **Cài đặt email** và chứng chỉ wildcard hoạt động qua bất kỳ tài khoản nào trong số đó. Công tắc proxy, việc xóa bộ nhớ đệm và Email Routing vẫn chỉ có ở Cloudflare. Panel chỉ gọi tới một nhà cung cấp khi bạn dùng đến nó, và chỉ hiện vài ký tự cuối của thông tin xác thực. Xem [DNS](./docs/dns).
- **Chuyển cả một máy chủ:** một loại sao lưu mới, **Thiết lập panel**, chứa những gì panel đã thiết lập xung quanh các website: phần mềm, thiết lập và chứng chỉ của các website, khóa SFTP, triển khai Git, cron job, chương trình chạy nền, quy tắc tường lửa và chuyển tiếp cổng, jail cho website, chặn quốc gia, cảnh báo, kho lưu trữ, lịch sao lưu và lịch quét mã độc, và tài khoản DNS. Trên máy chủ mới, nó liệt kê từng mục, rồi cài phần mềm, khôi phục các website từ bản sao lưu của chúng trên cùng kho lưu trữ đó và áp dụng những gì bạn đã đánh dấu, trong một tác vụ. Trên máy chủ mới, chặn quốc gia và chuyển tiếp cổng được kiểm tra lại trước khi áp dụng, như cách trang **Tường lửa & SSH** kiểm tra chúng. Nó không bao giờ chứa tài khoản quản trị, API key hay cấu hình riêng của panel. Xem [Chuyển cả một máy chủ](./docs/restore-new-server#move-a-whole-server).
- **Lịch sao lưu:** cứ 1 đến 12 giờ một lần; một lịch cho tất cả website, tất cả database hoặc tất cả ứng dụng, kèm những mục cần bỏ qua; và các file không đưa vào bản sao lưu của website, viết giống các dòng `.gitignore`. Sao lưu theo lịch chạy với mức ưu tiên CPU và ổ đĩa thấp hơn. Xem [Sao lưu](./docs/backups).
- **Database đã xóa được giữ 7 ngày:** xóa một database MariaDB, MySQL hoặc PostgreSQL sẽ lưu trước một bản sao nén, và **Database đã xóa** khôi phục nó cùng user, mật khẩu và website của nó. Bạn có thể giữ các bản sao từ 1 đến 90 ngày. Xóa một website cùng các database của nó cũng giữ lại các database theo cách đó. Xem [Database đã xóa](./docs/databases#deleted-databases).
- **Bảo trì bảng:** kiểm tra, sửa chữa, tối ưu và phân tích các bảng của một database MariaDB hoặc MySQL, và chuyển bảng MyISAM và Aria sang InnoDB. Dọn dẹp database PostgreSQL bằng VACUUM. Xem [Kiểm tra và sửa chữa bảng](./docs/databases#tables-and-repair) và [Dọn dẹp database PostgreSQL bằng VACUUM](./docs/postgresql#vacuum).
- **PHP slow log và giới hạn thời gian chạy cho từng website:** PHP-FPM ghi lại các request chạy lâu hơn số giây bạn chọn, kèm đoạn mã chúng đang chạy, và có thể dừng các request chạy quá lâu. Tab **Nhật ký** của website hiện slow log. Xem [Request chậm](./docs/websites#php-slow-log).
- **Dung lượng đĩa:** **Hệ thống** → **Dung lượng đĩa** quét ổ đĩa với mức ưu tiên thấp nhất và cho biết thứ gì đang chiếm chỗ, theo từng thư mục, kèm các file lớn nhất, và mở một thư mục trong **Tệp tin**. Các tác vụ khác vẫn chạy trong lúc quét. Xem [Dung lượng đĩa](./docs/os#disk-usage).
- **Trình quản lý file:** sao chép và di chuyển file và thư mục (khi tên đã tồn tại: bỏ qua, thay thế và chuyển mục cũ vào thùng rác, hoặc giữ cả hai), dung lượng thư mục, đổi chủ sở hữu, sửa chủ sở hữu và quyền của website, và xem trước ảnh, video và âm thanh. Xem [Tệp tin](./docs/files).
- **Giám sát:** biểu đồ I/O đĩa và swap, lịch sử được giữ 7, 30 hoặc 90 ngày, và biểu đồ dài tới 90 ngày. Các điểm cũ hơn được lấy trung bình, nên 90 ngày chiếm khoảng 2 MB. Xem [Thời gian giữ lịch sử](./docs/system#history-retention).
- **Cảnh báo:** cảnh báo CPU và bộ nhớ nêu tên 5 tiến trình dùng nhiều nhất. Cảnh báo trước khi tên miền của website hết hạn, tra cứu ở registry (mặc định tắt). Báo cáo hằng ngày về 24 giờ qua, vào giờ và qua các kênh bạn chọn (mặc định tắt). Xem [Cảnh báo tên miền hết hạn](./docs/mail-alerts#domain-expiry) và [Báo cáo hằng ngày](./docs/mail-alerts#daily-report).
- **WordPress:** **WP Admin** mở trang quản trị của website, đã đăng nhập sẵn mà không cần mật khẩu WordPress, bằng một mã chỉ dùng được một lần trong vòng một phút (chỉ từ phiên đăng nhập panel, không bao giờ bằng API key). **Kiểm tra file** so sánh lõi WordPress và các plugin với checksum của WordPress.org, và cài lại lõi cùng phiên bản sau khi sao lưu. Cài, cập nhật, kích hoạt, ngừng kích hoạt và xóa plugin và giao diện, hoặc tải lên file zip. Một công tắc yêu cầu công cụ tìm kiếm không lập chỉ mục website. Xem [WordPress](./docs/wordpress).
- **Jail cho website trong fail2ban:** chặn trong một thời gian những địa chỉ thử nhiều mật khẩu WordPress (`wp-login.php`, và `xmlrpc.php` trừ khi bạn bỏ nó ra), tìm những file chỉ kẻ tấn công mới tìm, hoặc nhập sai mật khẩu của website hết lần này đến lần khác, trên Nginx, Apache và OpenLiteSpeed. Các địa chỉ trong **Không bao giờ chặn** và địa chỉ của Cloudflare không bao giờ bị chặn. Xem [Jail cho website](./docs/security#website-jails).
- **Chặn quốc gia cho toàn máy chủ:** bỏ các kết nối mới từ những quốc gia bạn chọn, hoặc chỉ cho phép các quốc gia đó, trên mọi cổng hoặc trên SSH, panel và các website. Panel từ chối những cài đặt sẽ chặn mất địa chỉ của chính bạn hoặc một phiên đang mở. Các quy tắc nằm trong nhân (nftables), và không có chương trình nào phải chạy liên tục cho chúng. Xem [Chặn quốc gia cho toàn máy chủ](./docs/security#server-country-blocking).
- **Chuyển tiếp cổng:** chuyển một cổng của máy chủ này sang một cổng khác của chính nó, hoặc sang cổng của một máy khác, qua ufw. Xem [Chuyển tiếp cổng](./docs/security#port-forwarding).
- **Quét mã độc định kỳ mọi website:** hằng ngày hoặc hằng tuần, lần lượt từng website và chỉ khi máy chủ không bận, kèm cảnh báo khi tìm thấy điều gì mới. Nó không bao giờ tự cách ly file. Xem [Quét định kỳ mọi website](./docs/security#scheduled-malware-scan).

**Bảo mật**

- **Những gì ứng dụng và đích nhận được:** giờ Nginx và Apache chỉ gửi cho đích của website reverse proxy, website ứng dụng và ứng dụng Docker đúng địa chỉ của chính khách truy cập, trong `X-Forwarded-For` và `X-Real-IP`, và xóa các header chuyển tiếp mà khách tự ghi vào request (`Forwarded`, `True-Client-IP`, `X-Client-IP` và các header khác). Khách không còn giả làm địa chỉ khác được để lách giới hạn đăng nhập hay quy tắc theo địa chỉ của ứng dụng. OpenLiteSpeed cũng xóa các header đó, với những giới hạn mà tài liệu liệt kê. Xem [Ứng dụng hoặc đích nhận được gì](./docs/websites#what-the-app-or-upstream-receives).
- **CF-Connecting-IP** bị xóa khỏi request khi **Khách vào qua proxy của Cloudflare** đang tắt, nên khách không thể tự đặt header này cho một ứng dụng có đọc nó.
- **Những cổng website không chiếm được:** mã website (PHP-FPM, cron job, job `at`, website ứng dụng, chương trình nền, và các lệnh panel chạy bằng user của một website) giờ chỉ được lắng nghe trên cổng của chính nó. Trong lúc Redis, một database hay ứng dụng của website khác khởi động lại, một plugin bị hack không còn chiếm được cổng của nó để nhận những gì vốn gửi cho nó. Tính năng này dùng một chương trình nhỏ của nhân (BPF), cần systemd 249 trở lên (Ubuntu 22.04, Debian 12 và mới hơn), và không có chương trình nào phải chạy liên tục cho nó. Kiểm tra bảo mật cho biết khi nó không hoạt động được trên một máy chủ. Xem [Mã website và cổng của chương trình khác](./docs/security-check#bind-filter).
- **Chương trình nền** có ô **Cổng chương trình lắng nghe**. Website ứng dụng và chương trình nền không còn dùng được cổng của MariaDB, MySQL, PostgreSQL, Redis và Memcached.
- **Ứng dụng Docker:** file Compose không còn được tham gia vào namespace của một container khác hay vào mạng host.
- **Kiểm tra bảo mật:** thêm bốn mục kiểm tra, tổng cộng 28: bộ lọc cổng, các cổng dưới 1024 mà chương trình nào cũng chiếm được (`net.ipv4.ip_unprivileged_port_start`), chặn quốc gia đang bật nhưng chưa được nạp, và chuyển tiếp cổng tới database, bộ nhớ đệm hoặc dịch vụ tương tự. Xem [Kiểm tra bảo mật xem những gì](./docs/security-check#what-is-checked).

**Thay đổi**

- `DELETE /api/databases/{id}` và `DELETE /api/postgres/databases/{id}` giờ trả về `202` kèm một tác vụ lưu bản sao trước. Thêm `"skip_copy": true` để xóa ngay, không lưu bản sao (`200`). Xóa một website cùng các database của nó cũng trả về `202` kèm một tác vụ.
- **Cài đặt** → **Cloudflare** giờ là **Cài đặt** → **Nhà cung cấp DNS**, và token Cloudflare bạn đã lưu là tài khoản đầu tiên ở đó.
- **Cần xử lý** trên trang chủ báo về ổ đĩa từ khi đầy 85% (một cảnh báo, nghiêm trọng từ 90%), và dẫn tới **Hệ thống** → **Dung lượng đĩa**.
- Bấm vào file ảnh, video hoặc âm thanh trong **Tệp tin** sẽ mở bản xem trước thay vì trình soạn thảo.
- Lịch sử CPU giờ là giá trị trung bình của từng phút, không phải một lần đo mỗi phút: biểu đồ mượt hơn, và các đỉnh ngắn trông thấp hơn trước.
- Nginx và Apache đặt `X-Forwarded-For` chỉ gồm địa chỉ của khách, thay vì thêm nó vào danh sách có sẵn trong request. Nếu máy chủ này nằm sau một proxy hay bộ cân bằng tải khác (ngoài Cloudflare khi bật cài đặt đó), ứng dụng sẽ thấy địa chỉ của proxy đó.
- Vaultwarden cài từ phiên bản này đọc địa chỉ của khách từ `X-Forwarded-For`, nên ghi log đúng địa chỉ cả trên OpenLiteSpeed. Gotify cài từ phiên bản này tin các header chuyển tiếp của web server. Các bản cài trước đó giữ nguyên thiết lập cho tới lần cập nhật ứng dụng tiếp theo.
- Trong lúc một chứng chỉ được xác thực qua DNS, các thao tác khác trên website không còn phải chờ nó nữa.
- Sao lưu theo lịch cho tất cả website, database hoặc ứng dụng bắt đầu vài phút sau đầu giờ, rải từ :05 đến :25.
- Cài fail2ban giờ cũng cài nftables: việc chặn của các jail cho website và tính năng chặn quốc gia đều dùng nó.

**Đã sửa**

- Trên Nginx, không tạo được website có tên dài hơn 46 ký tự, tính cả `www.`: bước kiểm tra cấu hình thất bại. Giờ thiết lập Nginx của panel có đủ chỗ cho mọi tên miền.
- Xóa một website làm mất log của các website khác có tên bắt đầu bằng tên của nó, chẳng hạn `example.com.br` khi xóa `example.com`.
- Mật khẩu MariaDB hoặc MySQL có ký tự `#` làm hỏng kết nối của chính panel bằng user đó, ví dụ trong lúc nâng cấp.
- Việc sửa một bảng bị hỏng có thể bị bỏ qua mà không báo lỗi, và việc chuyển bảng sang InnoDB bỏ qua các bảng bị hỏng mà không báo gì.
- Ngay sau khi một tác vụ kết thúc, việc bắt đầu tác vụ khác có thể bị từ chối trong chốc lát vì đang bận.
- Trên máy chủ không có lệnh `iptables`, như Debian 12 không có ufw, việc chặn của fail2ban thất bại mà không báo gì: hành động chặn mặc định của nó cần lệnh đó. Giờ panel cho fail2ban chặn qua nftables trên những máy chủ như vậy.

**Trước khi cập nhật**

- v0.27.0 đổi định dạng cơ sở dữ liệu của panel (xem cảnh báo ở trên).
- Token Cloudflare của bạn trở thành tài khoản đầu tiên trong **Cài đặt** → **Nhà cung cấp DNS**. Bạn không cần làm gì.
- Script xóa database qua API giờ nhận `202` và một tác vụ, và việc xóa bị từ chối khi ổ đĩa không đủ chỗ cho bản sao. Thêm `"skip_copy": true` để xóa ngay, như trước.
- Ở lần chạy đầu tiên, v0.27.0 viết lại cấu hình web server của các website cho các header chuyển tiếp, và tải lại web server một lần. Trên Nginx, `/etc/nginx/conf.d/panel.conf` được thêm `server_names_hash_bucket_size 512;`, trừ khi các file `nginx.conf`, `conf.d` hoặc `sites-enabled` của riêng bạn đã đặt giá trị này.
- Ứng dụng đứng sau Cloudflare mà đọc `CF-Connecting-IP`, như Umami, chỉ thấy địa chỉ của khách khi bật **Khách vào qua proxy của Cloudflare**.
- Cron job của website, và những gì user của website giao cho `at`, không còn lắng nghe được trên cổng nào. Một job khởi động máy chủ, như `@reboot node server.js`, sẽ thất bại sau khi cập nhật: hãy chạy chương trình đó thành một **Chương trình nền** kèm các cổng của nó, hoặc thành một website ứng dụng.
- Ở lần chạy đầu tiên, v0.27.0 thêm bộ lọc cổng cho PHP-FPM, cron và at (một drop-in, `/etc/systemd/system/<unit>.d/nefo-bind.conf`) và gắn bộ lọc vào các dịch vụ đang chạy mà không khởi động lại chúng. Một chương trình nền tạo trước v0.27.0 vẫn có thể lắng nghe trên mọi cổng cho đến khi panel thấy nó chạy và biết được các cổng của nó, hoặc cho đến khi bạn điền **Cổng chương trình lắng nghe** rồi lưu.

## v0.26.0

Ngày 6/12/2026 · [Bản phát hành trên GitHub](https://github.com/nefocp/nefo/releases/tag/v0.26.0)

phpMyAdmin và Adminer có cổng riêng, mỗi website có quyền truy cập Redis riêng, và phần thứ hai của đợt rà soát bảo mật: người dùng của một website không còn chiếm được cổng mà panel hay web server vừa nhả ra, cũng không còn với tới website khác qua một Redis dùng chung. Hãy đọc mục **Trước khi cập nhật** trước.

**Mới**

- **phpMyAdmin và Adminer có cổng riêng:** giờ chúng mở trên cổng của công cụ database (cổng panel + 1, hoặc một cổng trống khác), dưới đường dẫn `/dbtools/`, không bao giờ ở địa chỉ của panel, nên trang chúng hiển thị không thể đóng vai panel. Panel mở chúng bằng một vé dùng một lần gắn với phiên đăng nhập của bạn, và đăng xuất là chúng đóng theo. ufw cho vào cổng này đúng những ai nó cho vào cổng panel, và trang **Cài đặt** có ghi cổng. Dấu trang cũ sẽ dẫn tới **Cơ sở dữ liệu**. Xem [Cổng của công cụ database](./docs/databases#tools-port).
- **Mỗi website một quyền truy cập Redis:** **Bảo mật Redis…** đặt mật khẩu cho Redis và chặn các lệnh quản trị của nó. Sau đó **Cấp quyền truy cập riêng cho website** tạo một user Redis chỉ với tới được key của chính nó, trong database riêng của nó, kèm các dòng để dán vào `wp-config.php`. Redis cài từ bây giờ được bảo mật ngay từ đầu. Xem [Ai được dùng Redis](./docs/databases#redis-access).
- **Kiểm tra bảo mật: chương trình lưu trữ chạy dưới tài khoản khác.** Procedure, function, trigger, event và view được nhập trước v0.25.0 có thể vẫn chạy bằng `root` và với tới các database khác. Bước kiểm tra liệt kê chúng, và panel có thể giao chúng cho tài khoản nhập dữ liệu của chính database đó, từng đối tượng một, giữ nguyên bản gốc nếu việc đó thất bại. Những đối tượng không đổi an toàn được thì tài liệu hướng dẫn cách sửa tay. Xem [Chương trình lưu trữ chạy dưới tài khoản khác](./docs/security-check#db-definers).
- **Kiểm tra bảo mật:** cảnh báo khi Redis không có mật khẩu, hoặc Memcached, được dùng chung bởi từ hai website chạy code trở lên. Giờ có 24 mục kiểm tra.

**Bảo mật**

- **Các cổng của panel luôn được giữ:** giờ systemd giữ cổng panel và cổng của công cụ database (unit `nefo.socket` và `nefo-tools.socket`), nên không chương trình nào khác trên máy chiếm được chúng khi panel khởi động lại hay cập nhật. Xem [Các cổng của panel luôn được giữ](./docs/security#socket-activation).
- **Máy chủ nội bộ của phpMyAdmin và Adminer** từng nghe trên một cổng ngẫu nhiên của 127.0.0.1. Khi cổng đó trống, chẳng hạn lúc web server tải lại cấu hình, người dùng của một website có thể chiếm nó, nhận các yêu cầu kèm token bí mật của công cụ, hoặc làm web server không khởi động được. Giờ chúng nghe trên một Unix socket trong thư mục chỉ root dùng được (Nginx), trên cổng 80 của 127.0.0.2 và 127.0.0.3 (Apache), hoặc trên một cổng dưới 1024 (OpenLiteSpeed), và panel không gửi gì tới chúng trước khi kiểm tra rằng đầu bên kia đúng là web server.
- **Webhook của Git deploy:** bộ nghe webhook của panel chuyển từ 127.0.0.1:7809 sang một Unix socket, nên người dùng của một website không còn nhận được webhook của website khác (GitLab gửi kèm chính chuỗi bí mật), cũng không kích hoạt hay chặn được việc deploy của chúng. Webhook tới lúc panel đang dừng sẽ nhận lỗi, còn website vẫn chạy bình thường.
- **Redis:** trang Redis của panel chỉ kết nối tới Redis qua Unix socket của nó, và không bao giờ gửi mật khẩu qua TCP cho một chương trình không chạy dưới user của Redis.
- **Moodle và Drupal** từng tạo một số tệp lúc chạy (PHP đã biên dịch trong bộ nhớ đệm của Moodle, template đã biên dịch của Drupal) mà mọi user trên máy đều ghi được, nên người dùng của website khác có thể sửa mã PHP mà website đó chạy. Giờ panel thêm vài dòng vào `config.php` hoặc `settings.php` của chúng để chuyện đó không xảy ra nữa, và sửa lại quyền tệp của các website đã có.

**Đã sửa**

- Docker Compose không cài được trên Debian 12, nên các app Docker không chạy được ở đó. Giờ panel lấy plugin Compose từ kho của chính Docker, chỉ đúng gói đó và được kiểm tra bằng khóa ký của Docker; bản thân Docker vẫn lấy từ Debian. Trên Debian 13, sau khi cài Docker thì không có lệnh `docker`.
- Đầu trang kiểm tra bảo mật ghi "Chưa kiểm tra lần nào" ngay cạnh thời điểm của lần kiểm tra trước.

**Trước khi cập nhật**

- v0.26.0 đổi định dạng cơ sở dữ liệu của panel (xem cảnh báo ở trên).
- Lần cập nhật từ v0.25.0 là lần cuối cổng panel bị bỏ trống vài giây lúc panel khởi động lại, như mọi lần cập nhật trước đây: v0.25.0 không thể bàn giao cổng. Vài giây sau khi chạy, v0.26.0 tự khởi động lại một lần để chuyển sang các socket unit, và từ đó systemd luôn giữ cổng.
- phpMyAdmin và Adminer cần cổng mới được mở trên tường lửa. Panel tự mở cổng này trong ufw. Nếu dùng firewalld hoặc tường lửa của nhà cung cấp, bạn tự mở: `nefo info` ghi cổng ở dòng **Tools:**, và **Mở bằng phpMyAdmin** sẽ nêu tên cổng khi trình duyệt không kết nối được.
- Redis đã cài sẵn không bị thay đổi: nó vẫn không có mật khẩu cho tới khi bạn chọn **Bảo mật Redis…**. Khi đó các website WordPress đang dùng nó cần các dòng mới trong `wp-config.php`. Hãy thêm `define( 'WP_REDIS_GRACEFUL', true );` trước, để chúng vẫn chạy trong lúc chuyển.
- Không cần đổi gì ở GitHub, GitLab hay Gitea: cấu hình của các website sẽ trỏ tới bộ nghe webhook mới sau lần chạy đầu tiên của v0.26.0.

## v0.25.0

Ngày 5/12/2026 · [Bản phát hành trên GitHub](https://github.com/nefocp/nefo/releases/tag/v0.25.0)

Địa chỉ thật của khách sau proxy của Cloudflare, và một bản phát hành bảo mật. Một đợt rà soát panel đã tìm ra những cách để người dùng của một website, một tệp được nhập, một bản sao lưu hay một khóa API chỉ-đọc vươn xa hơn mức được phép. Tất cả đều được sửa trong bản này: hãy cập nhật sớm, và đọc mục **Trước khi cập nhật** trước.

**Mới**

- **Khách vào qua proxy của Cloudflare:** một công tắc cho từng website, ở thẻ **Chặn truy cập**. Khi bật, web server lấy địa chỉ của khách từ header `CF-Connecting-IP`, nhưng chỉ với những yêu cầu đến từ địa chỉ của Cloudflare. Nhờ vậy log truy cập, PHP, danh sách địa chỉ bị chặn, giới hạn tốc độ, thống kê lượt truy cập và các ứng dụng thấy địa chỉ của khách thay vì của Cloudflare. Tính năng chạy trên Nginx và Apache. OpenLiteSpeed chỉ làm được việc này cho cả máy chủ, nên không có ở đó. Khi có website dùng tính năng này, panel cập nhật danh sách địa chỉ của Cloudflare mỗi tháng một lần. Xem [Khi đứng sau proxy của Cloudflare](./docs/websites#behind-cloudflare-s-proxy).

**Bảo mật**

- **Nhập SQL** (tải lên cơ sở dữ liệu, nhập website, khôi phục bản sao lưu) chạy client `mysql` bằng quyền root, nên một tệp dump có thể dùng các lệnh riêng của client: `\!` mở được shell root, còn `LOAD DATA LOCAL INFILE` đọc được bất kỳ tệp nào trên máy chủ. Cả hai giờ đều bị tắt, và việc nhập dừng lại kèm số dòng. Các procedure, function, trigger, event và view trong tệp dump được nhập giờ thuộc về tài khoản import riêng của cơ sở dữ liệu đó, không phải tài khoản mà tệp dump ghi (ví dụ `root`), nên chúng chỉ chạm được vào cơ sở dữ liệu của chính mình. Ngoài ra, quyền của người dùng cơ sở dữ liệu trên những tên có `_` còn với tới cả cơ sở dữ liệu khác (trong phân quyền của MySQL, `_` khớp với mọi ký tự): panel sửa lại các quyền này khi khởi động.
- **Bản sao lưu tìm thấy trên kho** không còn được tin như bản sao lưu của chính panel. Trước khi khôi phục, bạn đọc được bản sao lưu sẽ thiết lập những gì, và các chỉ thị Nginx riêng của nó cũng như reverse proxy về một địa chỉ trên chính máy chủ này chỉ được dùng nếu bạn tick chọn. Bản sao lưu website tìm thấy chỉ nạp các cơ sở dữ liệu của chính nó, các tệp mà bản lưu trữ gán cho root hoặc đánh dấu setuid được chuyển cho người dùng của website, và các liên kết trỏ ra ngoài website bị bỏ qua. Bản sao tên `.enc` mà không được mã hóa sẽ bị từ chối, còn bản sao không mã hóa trên một kho có mã hóa chỉ được đưa vào danh sách sau khi bạn xác nhận. Xem [Bản sao lưu tìm thấy trên kho](./docs/backups#found-backups).
- **Bản sao lưu ứng dụng:** khi khôi phục, panel chỉ lấy dữ liệu của ứng dụng từ bản lưu trữ và từ chối liên kết đặt ở chỗ các thư mục của ứng dụng. Tệp Compose và các secret của ứng dụng được kiểm tra trước mỗi lần khởi động.
- **Liên kết do người dùng của website đặt:** panel làm việc bằng quyền root trong thư mục của các website, và một liên kết tượng trưng (symlink) do người dùng PHP hoặc SFTP của website đặt có thể khiến khóa tệp, việc cài ứng dụng (WooCommerce, Moodle và các ứng dụng khác), việc đẩy bản staging WordPress, việc nhập website, việc giải nén hay trình quản lý tệp thay đổi tệp nằm ngoài website. Giờ chúng từ chối đi qua liên kết. Nginx chỉ phục vụ một tệp qua liên kết khi liên kết và tệp có cùng chủ sở hữu, nên một website không thể phục vụ tệp của website khác. Một named pipe (FIFO) không còn làm treo việc tải xuống, sao lưu hay quét mã độc.
- **OpenLiteSpeed** lấy địa chỉ của khách từ header `X-Forwarded-For`, `X-Real-IP` hoặc `CF-Connecting-IP`, mà khách nào cũng gửi được, nên có thể vượt qua danh sách địa chỉ bị chặn và chặn theo quốc gia. Giờ nó dùng địa chỉ của kết nối; panel sửa cài đặt của máy chủ khi khởi động. Ngoài ra, các dòng trong `.htaccess` của website có ký tự điều khiển, hoặc có `CacheKeyModify` khác với của plugin LiteSpeed Cache, có thể thêm cài đặt riêng vào cấu hình OpenLiteSpeed của website: giờ chúng bị bỏ qua.
- **Đăng nhập:** nhiều lượt thử gửi cùng lúc có thể đều được kiểm tra trước khi lượt sai đầu tiên được tính, vượt quá giới hạn 5 lần sai. Giờ mỗi lượt được tính trước khi kiểm tra, và các lượt dư nhận thông báo "Có quá nhiều lượt đăng nhập cùng lúc" mà không bị tính là sai. Mã 2FA và các biểu mẫu hỏi lại mật khẩu cũng vậy.
- **Khóa API:** khóa chỉ-đọc giờ chỉ đọc được trạng thái và các danh sách. Nó không còn đọc được log, nhật ký hoạt động, tác vụ, tiến trình, cron job, tệp hay bất cứ thứ gì chứa mật khẩu. Tạo khóa mới phải nhập mật khẩu, và mã 2FA nếu đã bật. Đổi mật khẩu cũng thu hồi luôn các khóa API, trừ khi bạn bỏ chọn **Xóa luôn các khóa API của tôi**, và `nefo reset-password` cũng vậy (`--keep-api-keys` để giữ lại). Terminal đang mở sẽ đóng khi bạn đăng xuất hoặc đổi mật khẩu. Xem [Khóa API](./docs/api).
- **phpMyAdmin và Adminer:** một giá trị trong cơ sở dữ liệu (ví dụ ảnh SVG) được hiện hoặc tải xuống qua hai công cụ này có thể chạy script tại địa chỉ của panel. Những gì chúng gửi mà không phải trang hay tệp của chính công cụ giờ được đặt trong sandbox hoặc gửi dưới dạng tệp tải xuống, và transformation wrapper của phpMyAdmin bị từ chối, trừ ảnh.
- **Cập nhật:** bản phát hành giờ ký cả số phiên bản. `nefo update` và **Kiểm tra cập nhật** từ chối bản phát hành không mới hơn phiên bản đang chạy (dùng `nefo update --downgrade` khi bạn thật sự muốn), nên ai đó phục vụ được các tệp phát hành cũ cũng không đưa được panel của bạn về một phiên bản có lỗi đã biết. Xem [Bản phát hành được kiểm tra thế nào](./docs/update#how-releases-are-verified).
- **Kho SFTP:** khi bạn lưu một kho mà máy chủ của nó giờ đưa ra khóa máy chủ (host key) khác với khóa đã tin cậy, panel dừng lại trước khi gửi mật khẩu hay khóa, và hiện cả hai dấu vân tay. Chỉ chọn **Tin cậy khóa mới và lưu** nếu bạn biết trước sự thay đổi này.
- Bản sao được mã hóa mà header của nó đòi thông số scrypt quá lớn sẽ bị từ chối, thay vì khiến việc khôi phục tốn rất nhiều bộ nhớ và thời gian.

**Thay đổi**

- Khi khóa tệp không khóa lại được sau một thay đổi, website hiện **Chưa khóa: không khóa lại được** kèm nút **Khóa lại**, thay vì trông như vẫn đang khóa, và panel thử lại mỗi giờ.

**Đã sửa**

- Cài Laravel hoặc Drupal bị lỗi ("//vendor/composer does not exist"), vì Composer chạy trong `/`.

**Trước khi cập nhật**

- v0.25.0 đổi định dạng cơ sở dữ liệu của panel (xem cảnh báo ở trên), và các bản phát hành đến v0.24.1 không ký số phiên bản, nên `nefo update` từ chối chúng. Muốn quay về thì phải cài bản cũ bằng tay, cùng bản chép `/var/lib/nefo` bạn đã làm trước khi cập nhật.
- Ở lần chạy đầu tiên, v0.25.0 viết lại cấu hình Nginx và OpenLiteSpeed của các website và sửa quyền cơ sở dữ liệu. Các website vẫn chạy bình thường.
- Website được khôi phục từ bản sao lưu tìm thấy trên kho trước bản cập nhật này đã được thiết lập theo mọi thứ bản sao lưu yêu cầu, kể cả chỉ thị Nginx riêng và địa chỉ proxy, và giờ panel coi các bản sao lưu đó là của chính mình. Nếu bạn từng khôi phục một bản sao lưu không phải do bạn tạo, hãy kiểm tra lại các website đó.
- Nhập tệp dump có lệnh của client `mysql` (dòng bắt đầu bằng `\`, như `\!` hay `\.`) hoặc có `LOAD DATA LOCAL INFILE` giờ sẽ dừng kèm lỗi. Tệp dump do `mysqldump`, phpMyAdmin và các panel khác tạo không có những thứ này. Procedure đọc cơ sở dữ liệu khác sẽ ngừng hoạt động, vì giờ nó chạy bằng tài khoản import của chính cơ sở dữ liệu của nó.
- Script đọc log hay tệp bằng khóa API chỉ-đọc giờ cần khóa toàn quyền, và tạo khóa qua API cần `password` (và `code` khi bật 2FA).

## v0.24.1

Ngày 28/11/2026 · [Bản phát hành trên GitHub](https://github.com/nefocp/nefo/releases/tag/v0.24.1)

Bản sao lưu website khôi phục được cả website ứng dụng và website reverse proxy, kiểm tra bảo mật nhanh hơn, và các bản sửa cho bảy ngôn ngữ.

**Thay đổi**

- **Bản sao lưu website ghi lại loại của website,** nên khi khôi phục trên máy chủ chưa có website đó, website ứng dụng (Node.js, Python, Java) được tạo lại kèm môi trường chạy, lệnh khởi động, cổng và giới hạn bộ nhớ, còn website reverse proxy kèm địa chỉ đích và các tùy chọn. Hãy cài môi trường chạy của ứng dụng ở trang **Phần mềm** trước. Bản sao lưu tạo bằng các bản cũ hơn vẫn được khôi phục thành website tĩnh. Bản sao lưu của website ứng dụng Docker sẽ bị từ chối, kèm các bước cần làm: cài ứng dụng từ Kho ứng dụng trước, rồi khôi phục bản sao lưu của ứng dụng. Xem [Khôi phục trên máy chủ mới](./docs/restore-new-server).
- **Kiểm tra bảo mật chạy các mục song song,** mỗi chương trình được hỏi tối đa 5 giây và cả lượt kiểm tra tối đa 25 giây. Mục nào không xong kịp được đánh dấu **kết quả chưa đầy đủ** thay vì giữ chân các mục khác. Xem [Kiểm tra bảo mật](./docs/security-check).

**Đã sửa**

- Trên máy chủ đang bận, kiểm tra bảo mật có thể chạy rất lâu rồi kết thúc bằng lỗi máy chủ.
- Trong container có giới hạn bộ nhớ, trang chủ tính cả page cache và phần bộ nhớ mà kernel tự giải phóng khi chương trình cần là đang dùng, nên bộ nhớ trông gần đầy sau một lần sao lưu hay một lần tải tệp lớn. Phần cài đặt swap giờ cũng hiện bộ nhớ của container.
- Trên máy chủ có kho PHP, phiên bản PHP mới nhất của kho (8.6 trên Ubuntu 24.04) bị nhận nhầm là PHP của chính bản phân phối: trang **Phần mềm** ghi lẫn nguồn của hai phiên bản, và web server cài sau đó nhận phiên bản này thay vì phiên bản của bản phân phối.
- Ứng dụng do danh mục Kho ứng dụng mới hơn thêm vào không có logo ở ngoài trang Kho ứng dụng.
- Với các ngôn ngữ có chữ dài hơn, menu tài khoản bị cắt mất danh sách ngôn ngữ (giờ chia hai cột), các thẻ trong bảng của website bị cắt mất tên (giờ xuống hai dòng), và thanh trên cùng có thể bị tràn xuống dòng thứ hai trên màn hình hẹp.
- Đã sửa một số câu chữ tiếng Trung, tiếng Nga và tiếng Indonesia trong giao diện.

## v0.24.0

Ngày 27/11/2026 · [Bản phát hành trên GitHub](https://github.com/nefocp/nefo/releases/tag/v0.24.0)

Giao diện bảy ngôn ngữ, sao lưu lên Google Drive, khôi phục trên máy chủ mới, và kiểm tra bảo mật.

**Mới**

- **Giao diện bằng bảy ngôn ngữ:** tiếng Trung, tiếng Tây Ban Nha, tiếng Bồ Đào Nha, tiếng Nga và tiếng Indonesia, bên cạnh tiếng Anh và tiếng Việt, kể cả nội dung của Kho ứng dụng. Mỗi ngôn ngữ là một tệp riêng mà trình duyệt chỉ tải về khi dùng tới, và các tệp của giao diện giờ được gửi đi ở dạng nén gzip: script chính giảm từ 478 KB xuống 163 KB.
- **Sao lưu lên Google Drive,** dùng OAuth client của riêng bạn, đăng nhập bằng mã thiết bị (device code), chỉ được truy cập các tệp do panel tạo ra, và việc tải lên tự chạy tiếp sau khi bị ngắt giữa chừng. Xem [Google Drive](./docs/backups#google-drive).
- **Bản sao từ xa được mã hóa:** mỗi kho lưu trữ (S3, SFTP, Google Drive) có thể mã hóa bản sao lưu mà nó nhận bằng một passphrase: scrypt và AES-256-GCM theo từng khối có đánh số, nên bản sao bị cắt cụt hay bị sửa đổi sẽ bị từ chối. Lệnh `nefo decrypt-backup` giải mã một bản sao bằng tay. Xem [Mã hóa bản sao](./docs/backups#encrypt-the-copies).
- **Khôi phục trên máy chủ mới:** **Tìm bản sao lưu** liệt kê các bản sao lưu trên một kho lưu trữ mà panel này chưa biết, và khi khôi phục, panel tạo website chưa có trên máy chủ, cùng tên miền, tên miền phụ (alias), phiên bản PHP, tệp tin và cơ sở dữ liệu kèm mật khẩu của chúng. Khôi phục bản sao lưu của một website đã xóa cũng tạo lại website đó theo cách này. Xem [Khôi phục trên máy chủ mới](./docs/restore-new-server).
- **Website:** nhân bản website ứng dụng Node.js, Python và Docker, và website có cơ sở dữ liệu PostgreSQL. Khi xóa website, bạn có thể giữ lại cơ sở dữ liệu của nó, và mặc định panel sao lưu website trước khi xóa. Một loại website mới, reverse proxy, chuyển tiếp tới bất kỳ địa chỉ nào, trên Nginx, Apache và OpenLiteSpeed. Xem [Website](./docs/websites#reverse-proxy-websites).
- **Kiểm tra bảo mật:** 22 mục kiểm tra nhanh máy chủ (SSH, tường lửa, bản cập nhật, cơ sở dữ liệu hay Redis mở ra Internet, cổng Docker đi vòng qua ufw, tệp truy cập được qua HTTP, chứng chỉ, cài đặt PHP…), mỗi mục có liên kết tới chỗ khắc phục, chạy khi bạn yêu cầu hoặc hằng ngày. Xem [Kiểm tra bảo mật](./docs/security-check).
- **Cảnh báo đăng nhập** cho các lần đăng nhập SSH (mọi lần, hoặc chỉ khi từ một địa chỉ mới), các đợt đăng nhập SSH sai dồn dập, và các lần đăng nhập panel. Xem [Cảnh báo đăng nhập](./docs/mail-alerts#sign-in-alerts).
- **Chặn quốc gia** cho từng website, dùng dữ liệu quốc gia miễn phí của DB-IP, chỉ tải về khi có website dùng tới. Tính năng này dùng được cả trên website reverse proxy. Xem [Chặn quốc gia và khóa file](./docs/website-protection).
- **Khóa file** cho từng website: mã nguồn của website chuyển sang chỉ đọc với tài khoản PHP và SFTP của nó, trừ các thư mục nó cần ghi, kèm cảnh báo hằng ngày (tùy chọn) khi tệp PHP thay đổi. Lệnh `nefo unlock-files` trả các tệp về như cũ trước khi bạn gỡ Nefo.
- **Cơ sở dữ liệu:** MariaDB 11.4, 11.8 và 12.3 LTS từ kho của MariaDB, và nâng cấp tại chỗ, có dump trước và có đường lui nếu thất bại; chuyển qua lại giữa MariaDB và MySQL, mang theo các database; xoay vòng (rotate) log truy vấn chậm. Xem [Cơ sở dữ liệu](./docs/databases#mariadb-versions).
- **PostgreSQL:** các phiên bản 15 đến 19 từ dự án PostgreSQL, truy cập từ xa cho từng database (TLS, scram-sha-256, mỗi địa chỉ một quy tắc tường lửa), và nâng cấp phiên bản chính (major), có dump trước và có đường lui. Các bản dump mà quá trình nâng cấp giữ lại được liệt kê, kèm nút xóa. Xem [PostgreSQL](./docs/postgresql).
- **Bản ghi email trên trang DNS:** MX, một bản ghi SPF gộp chung và DMARC cho Google Workspace, Microsoft 365, Zoho Mail, Cloudflare Email Routing hoặc nhà cung cấp khác, qua Cloudflare. Xem [DNS (Cloudflare)](./docs/dns#set-up-email-records).
- **Phần mềm:** Java (OpenJDK 17, 21 và 25) cho website ứng dụng, ionCube Loader cho từng phiên bản PHP, và PHP 8.6, tự xuất hiện để cài khi kho PHP có bản này. Xem [Phần mềm](./docs/software).
- **Kho ứng dụng:** thêm 15 ứng dụng, tổng cộng 42: Grafana, ntfy, Gotify, Memos, linkding, Navidrome, Vikunja, Actual Budget, changedetection.io, Healthchecks, listmonk, Kanboard, FreshRSS, Jellyfin và Mealie. Xem [Kho ứng dụng](./docs/apps).

**Thay đổi**

- Số liệu bộ nhớ theo đúng giới hạn bộ nhớ riêng của container (LXC), trên trang chủ, trong cảnh báo, ở trang thiết lập và trong các bước kiểm tra của Kho ứng dụng.
- Số liệu dung lượng đĩa trên trang thiết lập đã được sửa cho đúng, và tính cả danh sách gói của apt trên máy chủ chưa từng tải chúng về.
- Khi danh mục Kho ứng dụng mới hơn có ứng dụng mà panel cũ hơn không chạy được, panel chỉ bỏ qua đúng những ứng dụng đó. Ứng dụng do danh mục mới hơn thêm vào hiện đúng tên ở mọi nơi.

**Đã sửa**

- Không cài được PHP 8.5, vì OPcache không còn gói riêng.
- Trên Ubuntu 26.04, việc cài PostgreSQL (hoặc dịch vụ khác) có thể thất bại khi systemd tự khởi chạy lại chính nó (re-exec) sau apt. Giờ panel thử lại `systemctl` trong lúc chưa kết nối được tới systemd.
- Tường lửa web từng được đề xuất cả ở nơi bản phân phối không có module ModSecurity cho web server (Ubuntu 22.04 với Nginx). Giờ panel ghi rõ là tường lửa web không có cho trường hợp đó, kèm lý do.
- Dòng chữ trên trang WordPress khi còn trống bị dừng giữa chừng một câu.

## v0.23.0

Ngày 26/11/2026 · [Bản phát hành trên GitHub](https://github.com/nefocp/nefo/releases/tag/v0.23.0)

Khóa API, nhập website, trang thiết lập ban đầu, thêm máy chủ cơ sở dữ liệu và phiên bản PHP.

**Mới**

- **Khóa API** cho script của bạn, ở **Cài đặt** → **Khóa API**: chỉ đọc hoặc toàn quyền, danh sách địa chỉ IP được phép và ngày hết hạn. Khóa được gửi trong header `Authorization: Bearer` và panel chỉ lưu mã băm (hash) của nó; dùng sai khóa bị tính như một lần đăng nhập sai. Không khóa nào mở được terminal, Adminer, phpMyAdmin, tài khoản hay chính phần quản lý khóa. Khóa chỉ đọc không đọc được mật khẩu, tệp tin, bản xuất dữ liệu hay tải bản sao lưu về. Xem [Khóa API](./docs/api).
- **Nhập website** từ bản sao lưu đầy đủ của cPanel (website, cơ sở dữ liệu cùng user và mật khẩu, chứng chỉ và cron job), hoặc từ file nén website kèm bản dump SQL của aaPanel hay máy chủ khác. File nén độc hại bị từ chối, bản dump của MySQL 8 được chỉnh cho hợp với MariaDB, và nếu nhập thất bại thì mọi thứ đã tạo ra đều được gỡ bỏ. Xem [Nhập website](./docs/import).
- **Trang thiết lập** ở lần đăng nhập đầu tiên: chọn web server, phiên bản PHP, máy chủ cơ sở dữ liệu và thành phần thêm trên một trang, xem chúng cần khoảng bao nhiêu RAM và dung lượng đĩa, rồi cài tất cả trong một tác vụ. Lệnh `nefo setup` làm tương tự trên dòng lệnh, và trình cài đặt nhận cùng các tùy chọn đó. Không có tùy chọn thì trình cài đặt chạy như trước. Xem [Những việc đầu tiên](./docs/first-steps#set-up-the-server).
- **MySQL 8.4 LTS** thay cho MariaDB (mỗi máy chủ dùng một trong hai), lấy từ kho của Oracle với khóa ký được ghim cố định. Chỉ có trên máy chủ amd64.
- **phpMyAdmin**, chỉ vào được sau khi đăng nhập panel.
- **PostgreSQL** trên trang **Cơ sở dữ liệu**: database, chủ sở hữu, nhập và xuất, và sao lưu.
- **Memcached**, chỉ nghe trên chính máy chủ, không dùng UDP.
- **PHP 5.6 đến 7.3**, cho website chuyển từ máy chủ cũ sang. Các bản này chỉ cài sau khi bạn xác nhận, và không bao giờ được là phiên bản PHP duy nhất trên máy chủ.
- **Đánh dấu PHP hết vòng đời:** phiên bản nào đã qua hạn hỗ trợ bảo mật của PHP sẽ được đánh dấu trên trang **Phần mềm** và ở các website dùng nó. Phiên bản PHP đi kèm bản phân phối không bao giờ bị đánh dấu, vì bản phân phối vẫn tiếp tục vá lỗi cho nó. Xem [Phần mềm](./docs/software#end-of-life).
- **Composer** và **WP-CLI** trên trang **Phần mềm**.

**Thay đổi**

- Trên Ubuntu, các phiên bản PHP bổ sung giờ lấy từ `packages.sury.org`, vì `ppa:ondrej/php` không còn được cập nhật. Máy chủ nào đang dùng PPA này sẽ chuyển một lần khi panel khởi động: các tệp nguồn của PPA được dời sang `/var/lib/nefo/apt-backup`, không cài hay gỡ gói nào, và các gói PHP đã cài sẽ cập nhật từ nguồn mới sau lần `apt-get update` kế tiếp.

**Đã sửa**

- Website được tạo ở trạng thái tạm ngưng nay được lưu đúng là đang tạm ngưng.
- Thư mục mà panel tạo cho chương trình khác không còn bị gán quyền chặt của riêng panel (umask 077).
- Panel nhận ra phiên bản PHP của bản phân phối ngay trên máy chủ mới cài, trước khi apt tải danh sách gói về.
- Ký tự `@` đứng một mình (chính tên miền) không còn làm hỏng một thông báo trên trang DNS.
- Tác vụ bị lỗi đột ngột (panic) nay ghi stack trace vào log của panel.

## v0.22.0

Ngày 26/11/2026 · [Bản phát hành trên GitHub](https://github.com/nefocp/nefo/releases/tag/v0.22.0)

Theo dõi website, thêm kênh cảnh báo và DNS Cloudflare.

**Mới**

- **Theo dõi website:** mỗi website được kiểm tra 1 đến 10 phút một lần (mã trạng thái, một từ khóa nếu bạn đặt, và hạn của chứng chỉ). Website bị coi là ngừng hoạt động sau hai lần kiểm tra thất bại, và bạn nhận cảnh báo khi nó ngừng cũng như khi nó chạy lại. Panel hiển thị thời gian hoạt động trong 24 giờ và 7 ngày, thời gian phản hồi và các lần lỗi gần đây. Các yêu cầu kiểm tra không bị tính vào thống kê truy cập. Xem [Theo dõi](./docs/websites#monitoring).
- **Cảnh báo qua Discord, Slack và webhook.** Webhook được ký bằng HMAC-SHA256. URL đã lưu được che bớt, và khi gửi cảnh báo, panel từ chối địa chỉ trỏ về chính máy chủ, địa chỉ link-local và địa chỉ metadata của nhà cung cấp cloud. Xem [Thư và cảnh báo](./docs/mail-alerts).
- **Trang DNS cho các zone Cloudflare:** xem, thêm, sửa và xóa bản ghi, bật hoặc tắt proxy, xóa cache, và trỏ tên miền của website về máy chủ này, có xem trước thay đổi. Xem [DNS (Cloudflare)](./docs/dns).

## v0.21.0

Ngày 26/11/2026 · [Bản phát hành trên GitHub](https://github.com/nefocp/nefo/releases/tag/v0.21.0)

Công cụ hệ thống, khóa SSH và thêm tùy chọn cho website.

**Mới**

- **Trang Hệ thống:** cập nhật hệ điều hành (đánh dấu bản vá bảo mật, cài tất cả hoặc chỉ bản vá bảo mật, tự động cài bản vá bảo mật, báo khi cần khởi động lại), swap file và swappiness, múi giờ, đồng bộ đồng hồ, tên máy (hostname), TCP BBR và dọn dẹp ổ đĩa. Việc kiểm tra cập nhật chạy nền đợi 30 phút sau khi panel khởi động, và dùng lại danh sách gói đã làm mới trong 6 giờ trước đó. Xem [Hệ thống](./docs/os).
- **Khóa SSH** trên trang **Tường lửa & SSH**: xem, thêm và gỡ khóa. Khóa riêng tư (private key), khóa yếu và khóa trùng bị từ chối, và không gỡ được đường vào cuối cùng.
- **Website:** tắt HTTPS và xóa chứng chỉ, trên cả ba web server; HSTS, có thể kèm `includeSubDomains`; page cache cho từng website PHP trên Nginx, có nút xóa cache; nhân bản (clone) website PHP hoặc website tĩnh cùng tệp tin, cài đặt và cơ sở dữ liệu; đẩy bản staging WordPress lên website thật, sau khi sao lưu.

**Đã sửa**

- Các lần chạy apt của panel không bao giờ chồng lên nhau, và panel chờ khi chương trình khác đang giữ khóa apt thay vì báo lỗi.
- Trong container có `/etc/hosts` được bind-mount, tên máy được ghi thẳng vào tệp đó. Tên máy bị hệ thống từ chối sẽ có thông báo lỗi rõ ràng.

## v0.20.2

Ngày 26/11/2026 · [Bản phát hành trên GitHub](https://github.com/nefocp/nefo/releases/tag/v0.20.2)

**Thay đổi**

- Nginx nay nén CSS, JavaScript, SVG và phông chữ. Debian và Ubuntu mặc định chỉ nén HTML, nên trước đây các tệp này được gửi đi không nén. Thiết lập nào `nginx.conf` đã có thì được giữ nguyên. Máy chủ đang chạy sẽ nhận thay đổi này khi panel đã cập nhật khởi động.

**Đã sửa**

- Mỗi bản phát hành nay kèm danh mục kho ứng dụng đã ký. Trước đây, mỗi ngày panel tìm danh mục này một lần và ghi lỗi HTTP 404 vào log.

## v0.20.1

Ngày 26/11/2026 · [Bản phát hành trên GitHub](https://github.com/nefocp/nefo/releases/tag/v0.20.1)

**Đã sửa**

- Trình cài đặt bị lỗi trên mọi hệ điều hành được hỗ trợ: nó đọc nhầm số phiên bản của hệ điều hành trong `/etc/os-release` thay cho số phiên bản của chính nó, rồi cố tải một bản phát hành không tồn tại. Sau khi sửa, trình cài đặt đã được thử trên máy chủ Ubuntu 24.04 và Debian 12 mới cài.

## v0.20.0

Ngày 26/11/2026 · [Tag trên GitHub](https://github.com/nefocp/nefo/releases/tag/v0.20.0)

Bản phát hành công khai đầu tiên. Trình cài đặt của bản này bị lỗi (đã sửa ở v0.20.1), và trên GitHub bản này không có tệp phát hành nào, chỉ có tag. Hãy cài bản mới hơn.

Bản này gồm: website trên Nginx, Apache hoặc OpenLiteSpeed với PHP-FPM, ứng dụng Node.js và Python, chứng chỉ Let's Encrypt, triển khai từ Git và công cụ WordPress; kho ứng dụng với ứng dụng PHP và Docker; MariaDB, Redis, trình quản lý tệp, terminal trên web và sao lưu lên kho tương thích S3 và SFTP; tường lửa (ufw), fail2ban và cài đặt SSH có cơ chế chống tự khóa mình, tường lửa ứng dụng web và trình quét mã độc; bản phát hành có chữ ký và lệnh `nefo update`; giao diện tiếng Anh và tiếng Việt.
