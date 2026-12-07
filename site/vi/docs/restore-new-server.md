---
title: Khôi phục trên máy chủ mới
description: Tìm các bản sao lưu trên kho S3, SFTP hoặc Google Drive từ một máy chủ Nefo mới, khôi phục các website chưa có trên máy cùng database của chúng, chuyển cả một máy chủ cùng thiết lập panel của nó, và tự giải mã một bản sao lưu bằng tay.
---

# Khôi phục trên máy chủ mới

Nếu mất một máy chủ, một máy chủ mới có Nefo có thể tìm các bản sao lưu trên kho lưu trữ từ xa của bạn (tương thích S3, SFTP hoặc Google Drive) bằng **Tìm bản sao lưu**, rồi khôi phục chúng. Website chưa có trên máy chủ mới sẽ được tạo lại từ bản sao lưu, với tên miền, alias, phiên bản PHP, file và database của nó. Tính năng này có từ v0.24.0.

Khi có thêm một bản sao lưu **Thiết lập panel** nằm cạnh bản sao lưu của các website, máy chủ mới còn nhận lại thiết lập và chứng chỉ của các website, cron job, chương trình chạy nền, khóa SFTP, quy tắc tường lửa và mọi thứ còn lại, trong một tác vụ: xem [Chuyển cả một máy chủ](#move-a-whole-server).

Trang này hướng dẫn: tìm các bản sao lưu, chuyển cả một máy chủ, những gì một lần khôi phục tạo ra và không tạo ra, các loại bản sao lưu khác, và cách tự giải mã một bản sao. Về sao lưu nói chung, xem [Sao lưu](./backups).

## Bạn cần gì {#what-you-need}

- thông tin truy cập kho: bucket và các key của nó, tài khoản SFTP, hoặc một Google OAuth client thuộc cùng project Google Cloud;
- passphrase, nếu các bản sao được mã hóa;
- một máy chủ có Nefo, web server, các phiên bản PHP mà website của bạn dùng, và MariaDB hoặc MySQL (xem [Những việc đầu tiên](./first-steps#set-up-the-server)).

## Làm sao khôi phục một website trên máy chủ mới? {#restore-on-another-server}

1. Cài Nefo lên máy chủ mới, rồi cài web server, PHP và MariaDB (xem [Những việc đầu tiên](./first-steps)).
2. Vào **Sao lưu** → **Kho lưu trữ từ xa** và cấu hình đúng kho cũ: cùng bucket và thư mục, cùng máy chủ SFTP và thư mục, hoặc cùng thư mục Google Drive. Với Google Drive, hãy dùng cùng project Google Cloud (xem [Google Drive](./backups#google-drive)). Đánh dấu **Mã hóa bản sao lưu trước khi tải lên** với passphrase cũ là không bắt buộc: bạn cũng có thể nhập passphrase ở bước 4.
3. Chọn **Tìm bản sao lưu** trên dòng của kho. Panel liệt kê các file sao lưu trên kho chưa có trong danh sách sao lưu của nó, và đọc phần đầu của từng file (`manifest.json` của nó): file sao lưu cái gì, được tạo lúc nào, kích thước, phiên bản PHP và các database, và với website thì cả địa chỉ reverse proxy, lệnh khởi động ứng dụng và các chỉ thị web server riêng. Panel không tải phần còn lại về.
4. Nếu một số bản sao lưu đã mã hóa không mở được bằng passphrase của kho, hãy nhập passphrase đã dùng lúc tải chúng lên rồi chọn **Đọc lại**.
5. Chọn **Thêm vào danh sách** cho một bản sao lưu, hoặc **Thêm tất cả vào danh sách (…)**, kèm số bản sao lưu mà panel đọc được. Trên máy chủ không có gì thay đổi: các bản sao lưu giờ đã nằm trong danh sách **Sao lưu**, và chỉ được giữ trên kho. Trên kho có mã hóa, bản sao lưu không được mã hóa sẽ được đánh dấu **Không mã hóa**, và việc thêm nó cần bạn xác nhận (xem [Bản sao lưu tìm thấy trên kho](#found-backups)).
6. Khôi phục từng bản bằng **Khôi phục**, như ở [Khôi phục bản sao lưu](./backups#restore-a-backup). **Khôi phục** trong danh sách tìm được làm bước 5 và 6 cùng một lúc.

Bản sao lưu mà panel không đọc được vẫn nằm trong danh sách kèm lý do, ví dụ sai passphrase, file bị hỏng, hoặc manifest ghi một website khác với thư mục chứa file. **Tìm lại** đọc lại kho.

Các bản sao lưu tìm thấy trên kho không có checksum ghi trong danh sách, và không bao giờ có: mỗi lần khôi phục đều đọc toàn bộ file một lượt trước khi thay đổi bất cứ thứ gì, nên file bị hỏng sẽ bị từ chối. Panel không biết ai đã tạo chúng, nên khôi phục chúng với ít quyền hơn các bản sao lưu của chính panel: xem [Bản sao lưu tìm thấy trên kho](#found-backups).

## Chuyển cả một máy chủ {#move-a-whole-server}

Bản sao lưu của một website mang lại website đó cùng file và database của nó. Bản sao lưu **Thiết lập panel** (xem [Thiết lập panel](./backups#panel-settings)) mang lại những gì panel đã thiết lập xung quanh chúng: phần mềm, thiết lập và chứng chỉ của các website, khóa SFTP, triển khai Git, cron job, chương trình chạy nền, quy tắc tường lửa, cảnh báo, kho lưu trữ và lịch sao lưu. Khi cả hai nằm trên cùng một kho, máy chủ mới tiếp quản máy chủ cũ trong một tác vụ, từ v0.27.0.

### Trên máy chủ cũ {#on-the-old-server}

1. Cấu hình một kho lưu trữ từ xa, có đánh dấu **Mã hóa bản sao lưu trước khi tải lên** (xem [Kho lưu trữ từ xa](./backups#remote-storage)).
2. Thêm một lịch cho **Tất cả website** có đánh dấu **Tải lên cả kho lưu trữ từ xa**, và một lịch cho **Thiết lập panel**, cũng tải lên kho (xem [Sao lưu tự động](./backups#automatic-backups)). Database gắn với website đã nằm trong bản sao lưu của website đó; hãy thêm **Tất cả database** cho các database không thuộc website nào.
3. Ngay trước một lần chuyển đã lên kế hoạch, chọn **Sao lưu ngay** cho **Thiết lập panel** và cho các website đã thay đổi từ lần sao lưu gần nhất, có đánh dấu **Tải lên cả kho lưu trữ từ xa**.

### Trên máy chủ mới {#on-the-new-server}

1. Cài Nefo (xem [Cài đặt](./install)). Web server, PHP và các phần mềm khác có thể lấy từ bản sao lưu.
2. Vào **Sao lưu** → **Kho lưu trữ từ xa** và cấu hình đúng kho đó, với passphrase cũ nếu các bản sao được mã hóa.
3. Chọn **Tìm bản sao lưu** trên dòng của kho. Bản sao lưu thiết lập panel được liệt kê dưới tên máy của máy chủ cũ, kèm dòng **Thiết lập panel của máy chủ đó: khôi phục để chuyển máy chủ đó sang đây.** Bản sao lưu của các website cũng được liệt kê; bạn không cần thêm chúng vào danh sách.
4. Chọn **Khôi phục** trên bản sao lưu thiết lập panel. Hộp thoại **Chuyển (máy chủ cũ) sang máy chủ này** đọc bản sao lưu và liệt kê những gì nó sẽ thiết lập ở đây, theo từng nhóm, đúng thứ tự mà việc khôi phục áp dụng.
5. Kiểm tra các dấu chọn (xem [Những gì hộp thoại liệt kê](#what-the-dialog-lists)). Các mục có nhãn **Cần kiểm tra** sẽ chạy lệnh, thay đổi tường lửa hoặc quyết định dữ liệu và cảnh báo được gửi tới đâu: hãy đọc kỹ trước khi đánh dấu.
6. Gõ tên máy của máy chủ cũ và chọn **Chuyển sang đây**.

Việc chuyển chạy thành một tác vụ, tiến trình hiện trong log. Nó cài các phần mềm được đánh dấu trước, rồi khôi phục từng website được đánh dấu từ bản sao lưu mới nhất của website đó trên kho, sau đó áp dụng thiết lập của các website, cron job, chương trình chạy nền, tường lửa, các dịch vụ của panel và lịch sao lưu. Mục nào thất bại sẽ được ghi vào log và các mục khác vẫn tiếp tục; dòng cuối cho biết bao nhiêu mục đã được áp dụng và những mục nào thất bại. Cài phần mềm và khôi phục website lớn mất thời gian ngang với khi bạn tự làm bằng tay.

Khôi phục lại bản sao lưu thiết lập panel về sau vẫn an toàn: những gì đã được áp dụng sẽ hiện **Đã có ở đây**, và bạn có thể đánh dấu những gì đã bỏ qua lần đầu.

Tài khoản quản trị không nằm trong bản sao lưu: máy chủ mới giữ tài khoản quản trị, mật khẩu, khóa xác thực hai lớp, API key, cổng và đường dẫn bí mật của riêng nó.

### Những gì hộp thoại liệt kê {#what-the-dialog-lists}

Mỗi mục có một trạng thái. Chỉ những mục ở trạng thái **Mới** mới đánh dấu được:

| Trạng thái | Ý nghĩa |
|---|---|
| **Mới** | Chưa có trên máy chủ này. Được đánh dấu sẵn, trừ các mục có nhãn **Cần kiểm tra** trong bản sao lưu tìm thấy trên kho, và thiết lập của một website đã có ở đây |
| **Đã có ở đây** | Máy chủ này đã có mục này, nên việc chuyển bỏ qua nó |
| **Không có website** | Mục này thuộc về một website không có trên máy chủ này và cũng không được khôi phục trong lần chuyển này |
| **Không tìm thấy bản sao lưu** | Trên kho không có bản sao lưu nào của website. Chọn **Tìm bản sao lưu** trên kho, rồi mở lại hộp thoại |
| **Bị từ chối** | Việc chuyển không bao giờ áp dụng mục này; dòng bên dưới cho biết lý do |
| **Làm thủ công** | Panel không thiết lập được mục này từ bản sao lưu; dòng bên dưới cho biết cần làm gì |
| **Không có ở đây** | Máy chủ này không thể có mục này, ví dụ phần mềm mà hệ điều hành của nó không cung cấp |

Từng nhóm làm gì trên máy chủ mới:

| Nhóm | Việc chuyển làm gì |
|---|---|
| **Phần mềm** | Cài web server, các phiên bản PHP, database, Redis, các phiên bản Node.js và Docker như ở trang **Phần mềm**. Máy chủ đang dùng một web server khác thì giữ nguyên web server đó, và các website được thiết lập cho web server đó |
| **Website** | Khôi phục từng website từ bản sao lưu mới nhất của nó trên chính kho chứa bản sao lưu thiết lập panel, như mô tả ở [Khôi phục một website chưa có trên máy này](#restoring-a-website-that-doesn-t-exist-here). Website đã có ở đây được bỏ qua. Website của một ứng dụng Docker có trạng thái **Làm thủ công**: hãy cài ứng dụng từ Kho ứng dụng, rồi khôi phục bản sao lưu ứng dụng của nó |
| **Chứng chỉ** | Cài từng chứng chỉ kèm khóa riêng tư, trước các thiết lập cần đến nó (chuyển hướng sang HTTPS và HSTS). Máy chủ này gia hạn chứng chỉ Let's Encrypt từ 30 ngày trước khi hết hạn, khi DNS của website đã trỏ về đây. Chứng chỉ đã hết hạn có trạng thái **Bị từ chối** |
| **Thiết lập website** | Giới hạn PHP, PHP slow log và giới hạn thời gian chạy, bảo vệ bằng mật khẩu, chuyển hướng, HTTPS, bộ nhớ đệm trang, các lớp bảo vệ, địa chỉ bị chặn, và việc kiểm tra hạn tên miền khi nó bỏ qua website. Với website đã có ở đây, các mục này không được đánh dấu sẵn, nên thiết lập hiện tại của website được giữ nguyên trừ khi bạn đánh dấu |
| **Tài khoản SFTP** | Bật SFTP với cùng các khóa, nên các khóa riêng tư cũ vẫn đăng nhập được. Mật khẩu không được chuyển: tài khoản chỉ đăng nhập bằng mật khẩu có trạng thái **Bị từ chối**, hãy đặt mật khẩu mới ở tab **SFTP** của website |
| **Triển khai Git** | Cùng repository, nhánh, thư mục, script và secret webhook, nên webhook của repository vẫn hoạt động. Khóa triển khai (deploy key) là khóa mới: log hiện khóa đó, hãy thêm nó vào repository |
| **Giám sát hoạt động** | Như trên máy chủ cũ |
| **Truy cập Redis** | Cùng tên người dùng, mật khẩu và database, nên cấu hình của website vẫn chạy. Nếu ở đây không làm được như vậy, một quyền truy cập mới với mật khẩu mới được tạo, kèm cảnh báo trong log. Redis phải được cài sẵn |
| **Cron job** | Chạy bằng user của website, hoặc bằng root. Job đã có ở đây với cùng lịch chạy và lệnh sẽ được bỏ qua |
| **Chương trình chạy nền** | Khởi động bằng user của website, với cùng lệnh, thư mục và biến môi trường |
| **Tường lửa** | Thêm vào ufw các quy tắc mà panel thêm được (cho phép hoặc chặn một cổng, từ mọi nơi hoặc từ một địa chỉ). **Bật tường lửa** vẫn giữ mở SSH, cổng của panel và các cổng của website. Các quy tắc cho cổng của panel cũ không nằm trong bản sao lưu: máy chủ này mở cổng của riêng nó. Nếu máy chủ này chưa có ufw (Debian mặc định không có), mục **Cài ufw** chạy trước: ufw vẫn tắt cho tới khi tường lửa được bật. Chuyển tiếp cổng được kiểm tra trên máy chủ này như trang **Tường lửa & SSH** vẫn kiểm tra, trước khi được thêm: chuyển tiếp nào bị từ chối sẽ thất bại, kèm lý do trong nhật ký. |
| **Bảo mật** | Cài fail2ban, rồi đến jail cho website kèm các địa chỉ không bao giờ bị chặn. Chặn quốc gia được cơ chế chống tự khóa của máy chủ này kiểm tra trước, với địa chỉ của bạn và các phiên đang mở, và bị từ chối nếu nó chặn mất bạn. Lịch quét định kỳ mọi website |
| **Cảnh báo** | Các kênh cảnh báo, kèm địa chỉ và token của chúng, các cảnh báo đang bật, và báo cáo hằng ngày |
| **Kho lưu trữ từ xa** | Các kho lưu trữ, chỉ được lưu sau khi kiểm tra kết nối thành công. Máy chủ SFTP phải đưa ra đúng host key mà máy chủ cũ đã tin cậy |
| **DNS** | Các tài khoản nhà cung cấp DNS, kèm thông tin xác thực. Mỗi tài khoản được kiểm tra với nhà cung cấp trước khi lưu, như khi bạn thêm nó ở **Cài đặt** → **Nhà cung cấp DNS**. Tài khoản có cùng thông tin xác thực ở đây có trạng thái **Đã có ở đây** |
| **Mail** | Mail relay |
| **Thiết lập khác** | Thời gian giữ lịch sử giám sát và database đã xóa, khi máy chủ cũ không dùng giá trị mặc định. Máy chủ đã tự chọn giá trị riêng thì giữ nguyên, trừ khi bạn đánh dấu mục này |
| **Docker** | Các mạng Docker tạo ở thẻ **Mạng**, kèm subnet, gateway và thiết lập **Nội bộ**, cùng các registry riêng kèm thông tin đăng nhập. Docker phải được cài, trong lần chuyển này hoặc từ trước. Mạng được tạo với thiết lập mà panel không đặt là **Làm thủ công**, mạng có subnet trùng với một mạng ở đây là **Bị từ chối**. Container, dự án Compose, image và volume không được chuyển: xem [Docker](./docker#moving-to-a-new-server) |
| **Sao lưu tự động** | Các lịch sao lưu, kèm giờ chạy, số bản giữ lại, file không sao lưu và các đối tượng được bỏ qua |

### Những điều việc chuyển không bao giờ làm {#what-the-move-never-does}

- Quy tắc tường lửa chặn SSH, cổng của panel hoặc một dải cổng có trạng thái **Bị từ chối**: việc chuyển không bao giờ khóa bạn ở ngoài máy chủ. Quy tắc ở dạng mà panel không tự thêm (application profile, giới hạn kết nối, quy tắc cho chiều đi ra) có trạng thái **Làm thủ công**.
- Cron job của một user Linux không phải root và cũng không phải user của website nào có trạng thái **Bị từ chối**.
- Nó không ghi đè những gì máy chủ này đã có: website, cron job, chương trình, quy tắc hay lịch đã có ở đây được bỏ qua, và thiết lập của một website đã có ở đây chỉ được áp dụng nếu bạn đánh dấu.
- Nó chỉ áp dụng những gì hộp thoại đã hiện. Mỗi mục mang một checksum của việc nó sẽ làm; việc chuyển đọc lại bản sao lưu và bỏ qua mục nào có nội dung đã thay đổi kể từ lúc hộp thoại hiện nó, kèm dòng "the backup says something else now" trong log.

### Bản sao lưu thiết lập panel tìm thấy trên kho {#found-panel-backup}

Ai ghi được vào kho cũng có thể đặt một bản sao lưu thiết lập panel vào đó, hoặc sửa một bản có sẵn. Bản sao lưu mà **Tìm bản sao lưu** tìm thấy không có checksum được ghi, nên panel không biết ai đã tạo nó (xem [Bản sao lưu tìm thấy trên kho](#found-backups)). Khi đó hộp thoại sẽ cảnh báo, và mọi mục có nhãn **Cần kiểm tra** đều không được đánh dấu sẵn và hiện chính xác những gì nó sẽ thiết lập:

- cron job của root, kèm lịch chạy và lệnh;
- cron job và chương trình chạy nền của một website đã có ở đây;
- chương trình chạy nền, kèm lệnh, thư mục và biến môi trường;
- script triển khai Git;
- từng quy tắc tường lửa, và việc bật tường lửa;
- các kênh cảnh báo, các kho lưu trữ từ xa và mail relay, vì chúng quyết định cảnh báo, bản sao lưu và thư của máy chủ được gửi tới đâu;
- chỉ thị web server riêng của một website và reverse proxy tới một địa chỉ trên máy chủ này, lấy từ bản sao lưu của website, dưới dạng **Chỉ thị web server riêng của (site)** và **Reverse proxy của (site) đến máy chủ này**. Nếu không đánh dấu, website được khôi phục mà không có các chỉ thị đó, còn website có proxy chưa được chấp thuận thì không được tạo.

Chỉ đánh dấu những gì bạn nhận ra. Bản thân các website được khôi phục theo quy tắc của [Bản sao lưu tìm thấy trên kho](#found-backups): file của chúng không bao giờ mang theo liên kết tượng trưng, và database của chúng phải là database của chính chúng.

## Bản sao lưu tìm thấy trên kho {#found-backups}

Ai ghi được vào kho cũng có thể đặt một file vào đó, hoặc thay một file: những người dùng khác của tài khoản kho, nhà cung cấp, hoặc ai đó lấy được khóa của nó. Vì vậy panel khôi phục bản sao lưu mà nó tìm thấy trên kho (và bạn đã thêm vào danh sách) với ít quyền hơn các bản sao lưu do chính nó tạo, vốn có checksum được ghi từ lúc tạo:

- **Database.** Chỉ các database mà manifest của bản sao lưu liệt kê được khôi phục. Bản sao lưu website chỉ khôi phục database của chính website và các database chưa có trên máy chủ này: bản dump của một database thuộc website khác, hoặc không thuộc website nào, sẽ dừng việc khôi phục trước khi có gì thay đổi, kèm tên database và chủ của nó trong log. Nếu bản trong sao lưu cần thay database đó, hãy xóa database đó ở trang **Cơ sở dữ liệu** trước. Bản sao lưu database chỉ khôi phục chính database của nó.
- **Chỉ thị web server riêng của website** (các chỉ thị Nginx, Apache hoặc OpenLiteSpeed tùy chỉnh, trong phần thiết lập web server của website) được đưa nguyên văn vào cấu hình web server: chúng có thể chạy một chương trình bằng quyền root (một `CustomLog` của Apache ghi ra một chương trình) hoặc đọc file của website khác (một `alias` của Nginx). Hộp thoại khôi phục hiện chúng, và chúng chỉ được dùng nếu bạn đánh dấu **Dùng các chỉ thị này**. Nếu không, website được tạo mà không có chúng, và log hiện chúng để bạn thêm những chỉ thị cần thiết.
- **Website reverse proxy** chuyển tiếp tới địa chỉ link-local hoặc địa chỉ metadata của nhà cung cấp cloud sẽ không được tạo: hãy tự tạo website đó, rồi khôi phục. Website chuyển tiếp tới chính máy chủ này (`localhost` hoặc một địa chỉ của nó), chẳng hạn proxy đứng trước một ứng dụng chạy ở đây, chỉ được tạo nếu bạn đánh dấu **Tạo lại proxy này tới một địa chỉ trên máy chủ này** trong hộp thoại khôi phục, tức là chấp thuận đúng địa chỉ đó. Nếu không đánh dấu, việc khôi phục dừng lại trước khi thay đổi bất cứ thứ gì và cho biết lý do.
- **Thư mục.** File thuộc root được chuyển cho chủ của thư mục, bit setuid và setgid bị bỏ, và các liên kết tượng trưng trỏ ra ngoài thư mục bị bỏ qua; log liệt kê chúng.
- **Ứng dụng.** Chỉ dữ liệu của ứng dụng được lấy lại, như với mọi bản sao lưu ứng dụng: xem [Sao lưu ứng dụng](./backups#app-backups).
- **Mã hóa.** File có tên kết thúc bằng `.enc` phải được mã hóa: một file nén thường mang tên đó sẽ bị từ chối, vì panel không bao giờ tải lên file như vậy. Trên kho có mã hóa, bản sao lưu không được mã hóa được đánh dấu **Không mã hóa** trong **Tìm bản sao lưu**: nó được tải lên trước khi bật mã hóa, hoặc do người khác tải lên. Việc thêm nó cần bạn xác nhận.

Với bản sao lưu tìm thấy trên kho, hộp thoại khôi phục hiện những gì manifest của nó thiết lập trước khi bạn xác nhận: các database và, với website chưa có trên máy này, alias, địa chỉ reverse proxy, lệnh khởi động, runtime, cổng và quy tắc rewrite. Nếu bản sao được mã hóa bằng passphrase khác với passphrase của kho, hãy nhập passphrase đó rồi chọn **Đọc bản sao lưu** trước.

## Khôi phục một website chưa có trên máy này {#restoring-a-website-that-doesn-t-exist-here}

Khi website của một bản sao lưu chưa có trên máy chủ này, hộp thoại khôi phục sẽ báo điều đó, và việc khôi phục tạo website:

- với cùng tên miền và alias. Nếu một alias đã thuộc về website khác, website được tạo mà không có alias;
- với cùng phiên bản PHP, hoặc phiên bản mới nhất đã cài trên máy này, kèm một cảnh báo trong log;
- được đánh dấu là WordPress (hoặc ứng dụng khác) cùng quy tắc rewrite và các chỉ thị web server riêng, khi bản sao lưu có chúng. Với bản sao lưu tìm thấy trên kho, các chỉ thị chỉ được dùng nếu bạn chấp thuận trong hộp thoại khôi phục (xem [Bản sao lưu tìm thấy trên kho](#found-backups));
- với các file của nó, thuộc về user của website mới;
- với các database và user của chúng. Bản sao lưu tạo từ v0.24.0 trở đi giữ mật khẩu của từng user database, nên cấu hình riêng của website (`wp-config.php` và các tệp tương tự) vẫn chạy được. Với bản sao lưu cũ hơn, user nhận mật khẩu mới: WordPress tự nhận mật khẩu đó trong `wp-config.php`; với phần mềm khác, hãy chép mật khẩu từ **Cơ sở dữ liệu**.

Không có trong bản sao lưu của website nên không được tạo lại: chứng chỉ SSL (hãy cấp chứng chỉ mới ở tab **SSL / HTTPS** của website khi DNS đã trỏ về máy chủ mới), cron job, tài khoản SFTP, chương trình nền, chuyển hướng cả website và các cài đặt khác của website (bản sao lưu tạo bằng Nefo 0.28 trở lên có mang theo các thư mục được bảo vệ bằng mật khẩu và luật chuyển hướng). Bản sao lưu **Thiết lập panel** có những thứ này: xem [Chuyển cả một máy chủ](#move-a-whole-server).

Bản sao lưu tạo bằng Nefo 0.24.1 trở lên ghi lại loại của từng website: website ứng dụng (Node.js, Python, Java) được tạo lại kèm môi trường chạy, lệnh khởi động, cổng và giới hạn bộ nhớ; website reverse proxy kèm địa chỉ đích và các tùy chọn. Hãy cài môi trường chạy của ứng dụng ở trang **Phần mềm** trước; nếu thiếu, việc khôi phục sẽ dừng và báo cho bạn. Bản sao lưu tạo bằng các bản cũ hơn chỉ ghi phiên bản PHP, nên website như vậy được tạo lại thành website tĩnh: hãy tạo website trước với cùng tên miền và cùng loại (xem [Website](./websites#create-a-website)), rồi mới khôi phục, khi đó việc khôi phục chỉ thay file và database của nó.

Khôi phục không bao giờ thay một website khi chưa được xác nhận: bạn gõ tên miền của website vào hộp thoại, dù website đã có hay chưa. Khôi phục đè lên một website đang có sẽ thay file và database của nó, như mọi khi.

::: tip
Bản sao lưu website chứa mật khẩu của user các database, bên cạnh file và bản dump. Hãy coi bản sao lưu nhạy cảm như chính website. Mã hóa các bản sao từ xa giúp chúng không đọc được trên kho.
:::

## Các loại bản sao lưu khác {#other-kinds-of-backups}

| Loại | Trên máy chủ mới |
|---|---|
| **Database** | Được tạo lại nếu chưa có, với mật khẩu user lấy từ bản sao lưu khi bản sao lưu có lưu |
| **Thư mục** | Được tạo lại nếu chưa có |
| **Ứng dụng** | Cài ứng dụng từ Kho ứng dụng trước (image của nó được tải lại), rồi mới khôi phục |
| **Thiết lập panel** | Liệt kê những gì nó sẽ thiết lập ở đây và áp dụng những gì bạn đánh dấu: xem [Chuyển cả một máy chủ](#move-a-whole-server) |

## Tự giải mã một bản sao {#decrypt-a-copy-by-hand}

Bạn cũng có thể tự tải một file sao lưu từ kho về: từ S3 console, bằng một SFTP client, hoặc từ Google Drive trên trình duyệt. Một bản sao đã mã hóa (`.tar.gz.enc`) chỉ cần passphrase của nó. Hãy giải mã bằng chương trình `nefo`, trên bất kỳ máy chủ Linux nào đã cài nó:

```sh
nefo decrypt-backup example.com_20261126-030000.tar.gz.enc
```

Lệnh hỏi passphrase và ghi `example.com_20261126-030000.tar.gz` ngay bên cạnh. Xem [Dòng lệnh](./cli#nefo-decrypt-backup).

File sao lưu chứa các file của website trong `files/` và bản dump database trong `databases/`. Giải nén nó bằng `tar xzf`.

## Định dạng của bản sao đã mã hóa {#format-of-encrypted-copies}

Phần này để tham khảo, và để giải mã một bản sao mà không cần Nefo. Mọi số đều theo thứ tự big-endian.

| Vị trí (offset) | Kích thước | Nội dung |
|---|---|---|
| 0 | 7 | `NEFOENC` (ASCII) |
| 7 | 1 | Phiên bản định dạng: 1 |
| 8 | 1 | Cách sinh khóa: 1 = scrypt |
| 9 | 1 | Chi phí scrypt, log2(N): 16 |
| 10 | 1 | scrypt r: 8 |
| 11 | 1 | scrypt p: 1 |
| 12 | 1 | Thuật toán mã hóa: 1 = AES-256-GCM |
| 13 | 1 | log2(kích thước phần): 16, tức 64 KiB |
| 14 | 2 | Số 0 |
| 16 | 32 | Salt, ngẫu nhiên cho mỗi file |
| 48 | 12 | Giá trị kiểm tra khóa |
| 60 | 4 | CRC-32 (IEEE) của byte 0 đến 59 |

- scrypt(passphrase, salt, N, r, p) cho ra 44 byte. Byte 0–31 là khóa AES-256; byte 32–43 phải bằng giá trị kiểm tra khóa, nếu không thì passphrase sai.
- Sau header 64 byte là các phần (chunk). File sao lưu được cắt thành các phần có kích thước bằng kích thước phần. Phần cuối ngắn hơn, có thể rỗng, nên luôn có size ÷ chunk + 1 phần (làm tròn xuống, rồi cộng một), với size là kích thước file sao lưu và chunk là kích thước phần.
- Mỗi phần được niêm phong bằng AES-256-GCM, với header 64 byte làm dữ liệu bổ sung (additional data), và nonce gồm: số thứ tự của phần tính từ 0 (8 byte), 3 byte 0, rồi `01` cho phần cuối và `00` cho các phần khác. Mỗi phần được lưu dưới dạng ciphertext, theo sau là tag 16 byte.
- Kích thước của file mã hóa là 64 + size + 16 × (size ÷ 65536 + 1).
