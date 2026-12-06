---
title: Công cụ WordPress
description: Kiểm tra và cập nhật các website WordPress sau khi sao lưu database, đăng nhập WP Admin chỉ với một lần bấm, quản lý plugin và giao diện, kiểm tra file với wordpress.org, và dùng chế độ bảo trì, bản staging cùng nhiều công cụ khác.
---

# Công cụ WordPress

Công cụ WordPress của Nefo cho biết phiên bản và các bản cập nhật đang chờ của từng website WordPress, và cập nhật WordPress, plugin và giao diện chỉ với một lần bấm sau khi sao lưu database. Công cụ này còn đăng nhập WP Admin cho bạn mà không cần mật khẩu, cài và xóa plugin, giao diện, kiểm tra file với wordpress.org và cài lại lõi WordPress, bật tắt chế độ bảo trì, chế độ debug, tự động cập nhật và việc cho công cụ tìm kiếm lập chỉ mục, đặt lại mật khẩu quản trị, và tạo bản sao staging mà bạn có thể đẩy ngược lên website chính.

Công cụ áp dụng cho các website WordPress do Nefo cài: từ [Kho ứng dụng](./apps), bằng nút **Cài WordPress** trên một website PHP trống, hoặc là một bản staging. WordPress bạn tự tải lên sẽ không xuất hiện ở đây. Mục **WordPress** ở menu bên trái chỉ hiện khi máy chủ đã có website WordPress.

Công cụ dùng wp-cli, được Nefo tải bản phát hành mới nhất về ở lần dùng đầu và kiểm tra với checksum SHA-512 mà bản phát hành công bố. **Phần mềm** → **Công cụ** hiện phiên bản của nó và cho phép cập nhật (xem [Phần mềm](./software#tools)). wp-cli chạy bằng user Linux riêng của từng website với phiên bản PHP của website đó, và không nạp plugin hay giao diện, nên một plugin lỗi không gây cản trở.

## Cài WordPress {#install-wordpress}

Có hai cách:

- **Kho ứng dụng**: cài WordPress hoặc WooCommerce vào một website PHP trống. Xem [Kho ứng dụng](./apps).
- **Từ một website PHP trống**: mở tab **Tổng quan** của website rồi bấm **Cài WordPress**. Điền **Tên website**, **Tên đăng nhập quản trị** (đừng dùng `admin`: đó là tên kẻ tấn công thử đầu tiên), **Email quản trị** và **Mật khẩu quản trị**, hoặc để trống mật khẩu để panel tạo mật khẩu mạnh. Mật khẩu tự nhập cần 12 đến 128 ký tự, giống như trong kho ứng dụng. Bấm **Cài WordPress**.

WordPress cần MariaDB hoặc MySQL: hãy cài trước ở trang **Cơ sở dữ liệu** (xem [Cơ sở dữ liệu](./databases)). Nên bật HTTPS trước khi cài để WordPress dùng địa chỉ `https://` ngay từ đầu; nếu bật sau, Nefo sẽ tự chuyển WordPress sang. Hãy lưu thông tin đăng nhập khi nó hiện ra: mật khẩu sẽ không hiện lại.

## Danh sách website {#the-site-list}

Mở **WordPress** ở menu bên trái. Với mỗi website, bảng hiện:

| Cột | Nội dung |
|---|---|
| **Website** | Tên miền và phiên bản PHP. Bấm vào để mở tab **WordPress** của website. |
| **Phiên bản** | Phiên bản WordPress, kèm "Đã có WordPress …" khi có bản mới, hoặc "Đã mới nhất". |
| **Plugin và giao diện** | Số plugin, giao diện và số cần cập nhật. **Xem … bản cập nhật** liệt kê chúng. |
| **Chế độ** | **Bảo trì**, **Debug**, **Tự cập nhật** và **Ẩn khỏi tìm kiếm** khi đang bật. |

Nefo kiểm tra từng website khi bạn mở trang. Nút **Kiểm tra lại** ở trên cùng kiểm tra lại mọi website; mục cùng tên trong menu của một dòng chỉ kiểm tra website đó. Nếu không kiểm tra được, ví dụ vì database không chạy, dòng đó ghi "Không kiểm tra được website:" kèm lý do.

Nút **WP Admin** ở mỗi dòng đăng nhập bạn vào trang quản trị của website: xem [Đăng nhập WP Admin](#sign-in-to-wp-admin). Menu ở cuối dòng chứa các thao tác khác bên dưới. Tab **WordPress** của từng website cũng có đủ các thao tác và công tắc này.

## Đăng nhập WP Admin {#sign-in-to-wp-admin}

Nút **WP Admin** ở dòng của website, hoặc trên tab **WordPress** của website, mở trang quản trị của website trong tab mới, đã đăng nhập sẵn. Bạn không cần mật khẩu WordPress, và mật khẩu cũng không bị đổi.

1. Bấm **WP Admin**.
2. Chọn tài khoản ở mục **Quản trị viên**. Nefo nhớ lựa chọn này cho lần sau.
3. Bấm **Mở WP Admin**.

Nếu trình duyệt chặn tab mới, hãy cho phép cửa sổ bật lên với panel. Nút **Trang đăng nhập WordPress** mở trang đăng nhập thông thường của WordPress.

Cách hoạt động:

- Nefo thêm một plugin must-use nhỏ vào website, `wp-content/mu-plugins/nefo-login.php`, thuộc user của website. Plugin được thêm ở lần đầu bạn đăng nhập theo cách này, và được cập nhật khi Nefo cập nhật.
- Mỗi lần đăng nhập tạo một mã ngẫu nhiên mới. Database của website chỉ giữ bản băm (hash) của mã, gắn với website và tài khoản. Mã được gửi tới website trong một form do tab mới gửi đi (POST), nên không bao giờ xuất hiện trên thanh địa chỉ, lịch sử trình duyệt, access log của web server hay header `Referer`.
- Mã chỉ dùng được một lần, trong vòng một phút, và chỉ khi tài khoản vẫn là quản trị viên. Mã đã dùng, hết hạn hoặc sai sẽ hiện trang báo lỗi và không đăng nhập cho ai cả.
- Chỉ người đã đăng nhập panel mới làm được việc này: [khóa API](./api) thì không. Mỗi lần đăng nhập được ghi vào [nhật ký hoạt động](./security#activity-log), kèm website và tài khoản.

Tính năng chạy được khi bắt buộc HTTPS, với Nginx, Apache và OpenLiteSpeed. Nếu website có mật khẩu ở tab **Chặn truy cập**, trình duyệt sẽ hỏi mật khẩu đó trước. Đăng nhập từ panel bỏ qua các plugin xác thực hai lớp của WordPress: bước kiểm tra là chính lần đăng nhập của bạn vào panel, với [xác thực hai lớp](./security#two-factor-authentication) của panel. Một số ít plugin hỏi mã sau mỗi lần đăng nhập vẫn có thể hỏi mã đó.

Nefo từ chối khi website đang bị tạm ngưng hoặc ở chế độ bảo trì, và khi địa chỉ website trong WordPress (**Cài đặt** → **Tổng quan**) không phải tên miền nào của website.

Công tắc **Đăng nhập từ panel** trên tab **WordPress** của website cho biết plugin có đang ở đó không. Tắt nó sẽ xóa plugin và mọi mã chưa dùng. Lần bấm **WP Admin** tiếp theo sẽ thêm lại plugin.

## Cập nhật WordPress, plugin và giao diện {#update-wordpress-plugins-and-themes}

1. Bấm **Cập nhật tất cả** trên dòng của website, hoặc ở tab **WordPress** của website.
2. Xác nhận: "Sao lưu database của example.com, rồi cập nhật WordPress, mọi plugin và mọi giao diện?"

Việc cập nhật chạy nền kèm nhật ký:

1. Nefo xuất database ra `/var/www/example.com/tmp/panel-wp-backup-YYYYMMDD-HHMMSS.sql`. Chỉ user của website đọc được file này, và không ai mở được nó từ web. Nefo giữ ba file mới nhất. Nếu sao lưu lỗi, không có gì được cập nhật.
2. Nefo cập nhật WordPress và database của nó, rồi mọi plugin và mọi giao diện.
3. Website đang ở chế độ bảo trì thì vẫn giữ chế độ bảo trì.

Nếu có plugin hay giao diện không cập nhật được, nhật ký ghi lý do và tên file sao lưu database. Trên website đã [khóa file](./website-protection#lock-a-website-s-files), công cụ mở khóa file để cập nhật, bật tắt chế độ bảo trì, chế độ debug và tự động cập nhật, rồi khóa lại sau đó. Khi file đang bị khóa, bản thân WordPress không cập nhật được gì: hãy cập nhật ở đây. Muốn quay lại, hãy tải file sao lưu về từ **Tệp tin** rồi nhập vào ở trang **Cơ sở dữ liệu**: xem [Cơ sở dữ liệu](./databases). Muốn có cả bản sao file, hãy dùng [Sao lưu](./backups).

## Chế độ bảo trì {#maintenance-mode}

Chọn **Bật chế độ bảo trì**, hoặc bật công tắc **Chế độ bảo trì** ở tab **WordPress** của website. Khách truy cập sẽ thấy trang bảo trì của WordPress (HTTP 503). Chế độ này giữ nguyên cho tới khi bạn tắt trong panel bằng **Tắt chế độ bảo trì**.

Chế độ bảo trì là trang của chính WordPress. Muốn đóng cả website ở tầng web server, hãy tạm ngưng website: xem [Website](./websites).

## Chế độ debug {#debug-mode}

Chọn **Bật chế độ debug**, hoặc bật công tắc **Chế độ gỡ lỗi**. Nefo đặt `WP_DEBUG` và `WP_DEBUG_LOG` trong `wp-config.php` và giữ `WP_DEBUG_DISPLAY` tắt, nên lỗi được ghi vào nhật ký và không bao giờ hiện cho khách:

- lỗi của các request web nằm trong `/var/www/example.com/logs/php-error.log`: mở tab **Nhật ký** của website và chọn **Lỗi PHP**;
- lỗi khi chạy wp-cli nằm trong `/var/www/example.com/logs/wp-debug.log`: mở file này trong **Tệp tin**.

Xong việc thì tắt bằng **Tắt chế độ debug**.

## Tự động cập nhật {#automatic-updates}

**Bật tự động cập nhật** cho WordPress tự cập nhật mọi thứ: WordPress kể cả phiên bản lớn, mọi plugin và mọi giao diện.

**Tắt tự động cập nhật** đưa WordPress về mặc định: WordPress vẫn tự cài các bản vá bảo mật và bản nhỏ của chính nó, còn plugin và giao diện không tự cập nhật.

Cài đặt này áp dụng cho các plugin và giao diện đang có lúc bạn bật. Với plugin và giao diện thêm sau, hãy tắt rồi bật lại.

## Công cụ tìm kiếm {#search-engines}

**Yêu cầu công cụ tìm kiếm không lập chỉ mục** bật tùy chọn có sẵn của WordPress cho việc này (**Cài đặt** → **Đọc** trong WP Admin): mọi trang khi đó mang thẻ `noindex`, và trong những ngày sau website dần biến mất khỏi Google và các kết quả tìm kiếm khác. **Cho phép công cụ tìm kiếm lập chỉ mục** tắt lại tùy chọn này. Trên tab **WordPress** của website, đó là công tắc **Công cụ tìm kiếm**. Nếu website dùng bộ nhớ đệm trang, Nefo xóa bộ nhớ đệm để các trang thể hiện thay đổi ngay.

Khi website đang yêu cầu không lập chỉ mục, cột **Chế độ** ghi **Ẩn khỏi tìm kiếm**. Với website chính, mục này được đánh dấu cảnh báo, vì thường là do quên tắt sau khi làm website. Bản staging thì được ẩn có chủ ý.

Công cụ tìm kiếm vẫn có thể liệt kê một trang mà website khác trỏ link tới. Muốn giữ kín website, hãy khóa bằng mật khẩu ở tab **Chặn truy cập** của nó.

## Đặt lại mật khẩu quản trị {#reset-an-administrator-password}

1. Chọn **Đặt lại mật khẩu quản trị**.
2. Chọn tài khoản ở ô **Quản trị viên**. Danh sách gồm các user mang vai trò quản trị.
3. Chọn **Tạo mật khẩu mạnh ngẫu nhiên**, hoặc **Tự nhập mật khẩu** dài 12 đến 128 ký tự.
4. Bấm **Đặt mật khẩu**.

Nefo hiện mật khẩu mới một lần, kèm nút **Đăng nhập**. Tài khoản bị đăng xuất trên mọi thiết bị.

## Plugin và giao diện {#plugins-and-themes}

Chọn **Plugin và giao diện** trong menu của website, hoặc trên tab **WordPress** của website. Cửa sổ liệt kê các plugin và giao diện, kèm phiên bản, bản cập nhật có sẵn và trạng thái.

- **Cài đặt** plugin hoặc giao diện từ wordpress.org: gõ slug của nó, phần cuối địa chỉ (với `wordpress.org/plugins/classic-editor` thì là `classic-editor`). Giữ dấu chọn **Kích hoạt sau khi cài** để bật ngay.
- **Tải lên file zip** cài plugin hoặc giao diện từ file zip tối đa 256 MB, ví dụ một plugin bạn đã mua. File này thay thế plugin hoặc giao diện cùng tên.
- **Kích hoạt** hoặc **Ngừng kích hoạt** plugin. **Kích hoạt** một giao diện để dùng nó cho website.
- **Xóa** plugin hoặc giao diện: gõ tên của nó để xác nhận. Với plugin, ô **Xóa luôn dữ liệu của plugin** được chọn sẵn: quy trình gỡ cài đặt của chính plugin chạy trước và xóa những gì plugin đã lưu trong database, giống như WP Admin làm khi xóa plugin. Bỏ chọn để giữ dữ liệu đó, ví dụ khi muốn cài lại plugin sau này mà vẫn còn cài đặt cũ. Ô **Sao lưu file và database của website trước (ở trang Sao lưu)** được chọn sẵn, trừ khi bạn bỏ chọn. Plugin đang kích hoạt được ngừng kích hoạt trước. Không thể xóa giao diện đang dùng và giao diện cha của nó.

Việc cài và xóa chạy thành tác vụ có nhật ký, bằng chính user của website. Giao diện không có quy trình gỡ cài đặt: xóa giao diện là xóa các file của nó. Plugin must-use và drop-in không có trong danh sách. Trên website đã khóa file, Nefo mở khóa để thay đổi rồi khóa lại sau đó.

## Kiểm tra file {#check-the-files}

Chọn **Kiểm tra file** trong menu của website, hoặc trên tab **WordPress** của website, rồi bấm **Kiểm tra file**. Nefo so sánh các file của website với checksum mà wordpress.org công bố:

- **Lõi WordPress**: các file của phiên bản và ngôn ngữ đang cài. Mỗi file khác biệt được liệt kê là **Bị sửa**, **Bị thêm** (file trong `wp-admin` hoặc `wp-includes`, hoặc file `wp-*.php` ở thư mục chính, không thuộc WordPress) hoặc **Bị thiếu**.
- **Plugin**: từng plugin từ wordpress.org, so với các file của phiên bản đang cài. Plugin không có trên wordpress.org, như plugin trả phí, được nêu tên nhưng không được kiểm tra.

File bị thay đổi có thể là dấu hiệu website bị hack, hoặc do ai đó sửa tay. Kết quả được giữ đến lần kiểm tra sau. Để sửa một plugin, hãy cập nhật nó, hoặc xóa rồi cài lại trong **Plugin và giao diện**.

### Cài lại lõi WordPress {#reinstall-wordpress-core}

**Cài lại lõi…** tải lại đúng phiên bản và ngôn ngữ WordPress từ wordpress.org, rồi ghi đè lên các file lõi của website. Gõ tên miền để xác nhận.

1. Nefo sao lưu file và database của website. Bản sao lưu nằm ở trang [Sao lưu](./backups). Nếu sao lưu lỗi, không có gì bị thay đổi.
2. Các file của `wp-admin`, `wp-includes` và thư mục chính được thay bằng file từ wordpress.org, thuộc user của website. `wp-config.php` và `wp-content` (giao diện, plugin, tệp tải lên) được giữ nguyên.
3. Với **Xóa luôn các file bị thêm trong wp-admin và wp-includes**, những file ở đó không thuộc WordPress sẽ bị xóa. File thừa ở thư mục chính chỉ được liệt kê: hãy xóa chúng trong **Tệp tin** nếu không cần.
4. Nefo kiểm tra lại các file và hiện kết quả.

## Tạo bản staging {#make-a-staging-copy}

Bản staging là một website thứ hai chứa bản sao của website, để bạn thử thay đổi mà không đụng tới website thật. Website thật vẫn chạy trong lúc sao chép.

1. Chọn **Nhân bản sang staging**.
2. Kiểm tra **Tên miền của website staging**. Mặc định là `staging.example.com` nếu bạn không đổi.
3. Bấm **Tạo bản staging**.
4. Trỏ DNS của tên miền staging về máy chủ này, rồi bật HTTPS ở tab **SSL / HTTPS** của nó.

Bản staging có:

- một website PHP mới cùng phiên bản PHP, với user Linux riêng;
- một cơ sở dữ liệu mới chứa bản sao nội dung;
- bản sao các file trong `public`, với `wp-config.php` trỏ tới cơ sở dữ liệu mới. Các drop-in cache (`object-cache.php`, `advanced-cache.php`) và liên kết tượng trưng (symlink) không được chép;
- địa chỉ website được thay bằng địa chỉ mới ở mọi nơi trong cơ sở dữ liệu;
- yêu cầu công cụ tìm kiếm không lập chỉ mục;
- cùng quy tắc rewrite với website thật.

Website staging bắt đầu bằng `http://`, chưa có chứng chỉ. Nếu một bước bị lỗi, Nefo xóa mọi thứ đã tạo cho bản staging.

Nefo từ chối tạo bản staging khi:

- MariaDB không chạy;
- tên miền staging đã có website dùng, hoặc thư mục của nó đã có trong `/var/www`;
- `wp-config.php` không nằm trong thư mục `public` của website, hoặc `public` là liên kết tượng trưng;
- `DB_NAME` trong `wp-config.php` không phải chuỗi đơn giản trong dấu nháy, hoặc tên cơ sở dữ liệu có ký tự ngoài chữ thường, chữ số và `_`;
- cơ sở dữ liệu của website nằm trên máy chủ khác;
- website là mạng multisite.

::: tip
Ai cũng mở được website staging khi DNS của nó đã trỏ về máy chủ. Muốn giữ kín, hãy khóa bằng mật khẩu ở tab **Chặn truy cập** của nó: xem [Website](./websites).
:::

## Đẩy bản staging lên website chính {#push-the-staging-copy-to-the-live-site}

Khi những thay đổi đã thử trên bản staging đã ổn, hãy chép chúng đè lên website chính. Nefo nhớ mỗi bản staging được tạo từ website nào. Các bản staging tạo trước khi Nefo có nút này, và các [bản nhân bản](./websites#clone-a-website) của một website, không gắn với website chính nào nên không đẩy lên được.

1. Ở hàng của website staging, chọn **Đẩy lên bản chính**, hoặc bấm **Đẩy lên bản chính** ở tab **WordPress** của nó. Danh sách website ghi "Bản staging của example.com" dưới website staging.
2. Chọn nội dung cần đẩy:
   - **File và database**;
   - **Chỉ file (giao diện, plugin, tệp tải lên)**: website chính giữ nguyên bài viết, trang, đơn hàng và cài đặt;
   - **Chỉ database (bài viết, trang, cài đặt)**: website chính giữ nguyên các file.
3. Gõ tên miền của website chính để xác nhận, rồi bấm **Đẩy lên bản chính**.

Việc đẩy chạy như một tác vụ có nhật ký riêng:

1. Nefo sao lưu file và cơ sở dữ liệu của website chính. Bản sao lưu nằm ở trang [Sao lưu](./backups). Nếu sao lưu lỗi, không có gì được đẩy lên.
2. Website chính hiện trang bảo trì. Nếu trước đó website đã ở chế độ bảo trì, nó vẫn ở chế độ bảo trì sau khi đẩy.
3. **File**: các file trong thư mục `public` của website staging thay cho file của website chính, và thuộc user Linux của website chính. File nào bản staging không có sẽ bị xóa khỏi website chính; file cùng kích thước và ngày giờ được giữ nguyên. Website chính giữ `wp-config.php` của riêng nó, các drop-in cache (`object-cache.php`, `advanced-cache.php`) và các liên kết tượng trưng (symlink). Trong `.user.ini` và `wordfence-waf.php`, thư mục staging được thay bằng thư mục của website chính.
4. **Cơ sở dữ liệu**: cơ sở dữ liệu chính được làm trống rồi nhận bản sao cơ sở dữ liệu staging. Sau đó Nefo làm ngược lại những gì bản staging đã làm: địa chỉ staging (cả `http://` lẫn `https://`, cả dạng JSON) và thư mục staging được thay bằng địa chỉ và thư mục chính ở mọi nơi, website chính lấy lại địa chỉ và cài đặt cho công cụ tìm kiếm của nó. Bộ nhớ đệm đối tượng được xóa, và WordPress tạo lại quy tắc rewrite ở lượt truy cập kế tiếp.
5. Chế độ bảo trì được tắt, kể cả khi một bước bị lỗi.

::: warning
Việc đẩy thay thế website chính. Những gì thêm vào website chính kể từ lúc tạo bản staging sẽ mất: đơn hàng, bình luận và người dùng mới khi đẩy cơ sở dữ liệu, tệp tải lên khi đẩy file. Nếu website chính không chạy sau khi đẩy, hãy khôi phục bản sao lưu ở bước 1 trên trang **Sao lưu**.
:::

Nefo từ chối đẩy khi:

- website không phải bản staging, hoặc website chính của nó đã bị xóa;
- thư mục `public` của bản staging hoặc của website chính là liên kết tượng trưng (một website bị hack có thể trỏ nó tới thư mục của website khác);
- bạn đẩy cơ sở dữ liệu mà MariaDB không chạy, cơ sở dữ liệu chính không có trên trang **Cơ sở dữ liệu**, hai website dùng chung một cơ sở dữ liệu, tiền tố bảng (`$table_prefix`) của chúng khác nhau, hoặc một lý do trong danh sách ở trên áp dụng cho `wp-config.php` của một trong hai website.

Cài đặt trong `wp-config.php` không bao giờ được đẩy lên: hãy tự sửa trên website chính.

## Xóa bản staging {#delete-a-staging-copy}

Muốn xóa bản staging, hãy xóa website của nó và đánh dấu **Xóa luôn các database của website**: xem [Xóa website](./websites#delete-a-website). Xóa bản staging không làm thay đổi website chính của nó.

Xóa website chính thì bản staging vẫn còn, nhưng không đẩy lên được nữa: hộp thoại xóa ghi "Đây là website chính của bản staging …".
