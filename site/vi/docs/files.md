---
title: Tệp tin
description: Duyệt, sửa, tải lên, tải về, tìm kiếm, sao chép, di chuyển, nén và giải nén file ngay trên trình duyệt, xem trước ảnh và media, đo dung lượng thư mục, đổi chủ sở hữu, sửa quyền của website, và khôi phục các mục đã xóa từ thùng rác.
---

# Tệp tin

Trang **Tệp tin** của Nefo là trình quản lý file ngay trên trình duyệt: duyệt thư mục, sửa file văn bản tối đa 2 MB, xem trước ảnh, video và âm thanh, tải lên tối đa 4 GB mỗi lần, tải về, tải file từ URL, tìm theo tên hoặc nội dung, sao chép và di chuyển nhiều mục cùng lúc, nén và giải nén, đo dung lượng thư mục, đổi chủ sở hữu và sửa chủ sở hữu và quyền của website, và khôi phục các mục đã xóa từ thùng rác giữ trong 30 ngày. Bên trong thư mục của một website, trình quản lý file làm việc bằng user của website và không ra được ngoài thư mục đó.

Trang này hướng dẫn từng việc trên. Panel chạy bằng quyền root, nên trang này cũng giải thích bạn được vào đâu và panel từ chối thay đổi những gì.

## Di chuyển giữa các thư mục {#find-your-way}

Trình quản lý file mở ở `/var/www`, nơi mỗi website có một thư mục riêng, ví dụ `/var/www/example.com`.

- Chọn tên một thư mục để mở nó. **Lên** đưa bạn về thư mục cha, **Làm mới** đọc lại thư mục.
- Mỗi phần của đường dẫn ở trên cùng đều bấm được. Nút hình ngôi nhà (**Website**) đưa bạn về `/var/www`.
- Để tới thẳng một thư mục bất kỳ, chọn nút cây bút (**Gõ đường dẫn**), gõ đường dẫn tuyệt đối như `/etc/nginx`, rồi chọn **Đi**.
- Bảng có các cột **Tên**, **Dung lượng**, **Quyền**, **Chủ sở hữu** và **Sửa lần cuối**. Thư mục có hơn 5.000 mục chỉ hiện 5.000 mục đầu tiên.

## Bạn được vào đâu {#what-you-can-reach}

Bên ngoài thư mục website, bạn làm việc với quyền root trên toàn bộ hệ thống file.

Bên trong thư mục của một website, ví dụ `/var/www/example.com`, mọi thao tác chỉ giới hạn trong thư mục đó, và một nhãn ghi tên miền hiện cạnh đường dẫn:

- Đường dẫn không thể leo ra ngoài bằng `..`, và liên kết tượng trưng không thể trỏ ra ngoài thư mục. Một site bị hack có cài sẵn liên kết tới `/etc` cũng không lừa được panel động vào file hệ thống.
- File và thư mục mới thuộc về user của website, để PHP của site dùng được chúng.
- Không thể sao chép, di chuyển, nén hay giải nén giữa thư mục của một website và thư mục khác. Thay vào đó, hãy tải file về rồi tải lên chỗ bạn cần.
- Khi file của website đang [bị khóa](./website-protection#lock-a-website-s-files), bạn chỉ thay đổi được các thư mục cho phép ghi của nó và các thư mục `tmp` và `logs`. Ở những chỗ khác trong thư mục website, trình quản lý file từ chối và báo rằng file đang bị khóa. Ở đó nó cũng không thay đổi gì qua liên kết tượng trưng, vì user của website có thể đặt trong thư mục được ghi một liên kết trỏ vào thư mục bị khóa.

Các thư mục sau không thể xóa, đổi tên hay đổi quyền:

- `/`, `/bin`, `/boot`, `/dev`, `/etc`, `/home`, `/lib`, `/lib64`, `/opt`, `/proc`, `/root`, `/run`, `/sbin`, `/srv`, `/sys`, `/tmp`, `/usr`, `/var`;
- `/var/www`, `/var/lib`, `/var/log`, `/var/lib/nefo` và `/etc/nefo`;
- thư mục gốc của từng website, ví dụ `/var/www/example.com` (các file bên trong vẫn thay đổi được);
- thư mục thùng rác `/var/lib/panel-trash` và các thư mục chứa nó.

## Sửa file {#edit-a-file}

1. Chọn tên file. File mở trong trình soạn thảo.
2. Sửa nội dung. Ctrl+S để lưu, phím Tab chèn một ký tự tab.
3. Chọn **Lưu**, rồi **Đóng**.

Trình soạn thảo mở được file văn bản tối đa 2 MB. File nhị phân và file lớn hơn bị từ chối: hãy tải chúng về. FIFO và các file đặc biệt khác cũng bị từ chối, kể cả khi một file bị đổi thành chúng ngay lúc đang mở. File sau khi lưu vẫn giữ nguyên quyền và chủ sở hữu. Nếu bạn đóng trình soạn thảo khi còn thay đổi chưa lưu, panel sẽ hỏi trước.

Để tạo file, chọn **File mới**, nhập tên ở ô **Tên file mới** rồi chọn **OK**. Để tạo thư mục, chọn **Thư mục mới**. File mới có quyền `0644`, thư mục mới có quyền `0755`.

## Xem trước ảnh, video và âm thanh {#preview-images-video-and-audio}

Chọn tên của một file ảnh, video hoặc âm thanh, hoặc mở menu của nó và chọn **Xem trước**. Bản xem trước mở trong một cửa sổ có nút **Tải về**.

| Loại | Phần mở rộng | File lớn nhất |
|---|---|---|
| Ảnh | `.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.avif`, `.bmp`, `.ico` | 20 MB |
| Hình vẽ SVG | `.svg` | 2 MB |
| Video | `.mp4`, `.m4v`, `.webm`, `.ogv` | 4 GB |
| Âm thanh | `.mp3`, `.m4a`, `.ogg`, `.oga`, `.opus`, `.wav`, `.flac` | 4 GB |

- Video và âm thanh phát ngay trong trình duyệt. Trình duyệt chỉ tải những đoạn cần, nên bạn tua được cả trong file lớn.
- File SVG có thể chứa script. Panel chỉ hiện nó như một bức ảnh, giống cách trang web hiện ảnh, nên không gì trong file chạy được. Khi mở riêng, file được tải về, không bao giờ hiện thành một trang của panel. Để sửa file SVG, mở menu của nó và chọn **Sửa**.
- Mỗi phần mở rộng có một kiểu nội dung cố định, và panel báo trình duyệt không được đoán kiểu khác, nên một trang web đổi tên thành `.png` không bao giờ chạy được.
- File PDF và các loại tài liệu khác không xem trước được: hãy tải về.

## Tải file lên {#upload-files}

1. Mở thư mục bạn muốn tải file vào.
2. Chọn **Tải lên** và chọn một hoặc nhiều file.
3. Nếu đã có file cùng tên, panel hỏi trước khi ghi đè.

Thanh tiến trình cho biết quá trình tải lên. Mỗi lần tải lên tối đa 4 GB tổng cộng. File tải lên có quyền `0644`. Trong thư mục website, file thuộc về user của website; ở nơi khác, file thuộc về root.

## Tải file về {#download-a-file}

Mở menu của file và chọn **Tải về**. Chỉ tải về được file, không tải được FIFO hay các file đặc biệt khác. Muốn tải cả thư mục, hãy nén nó trước.

## Tải file từ URL {#download-from-a-url}

Máy chủ có thể tải một file từ Internet thẳng vào thư mục, không cần qua máy tính của bạn.

1. Mở thư mục đích và chọn **Tải từ URL**.
2. Nhập **Địa chỉ file (URL)** và chọn **Tải về**.
3. Log hiện tiến trình. Bạn có thể chọn **Ẩn (vẫn tiếp tục tải)**.

Quy tắc:

- Chỉ địa chỉ `http` và `https`, tối đa 5 lần chuyển hướng.
- File tối đa 2 GB.
- Panel không bao giờ tải từ mạng nội bộ của máy chủ: địa chỉ loopback, địa chỉ mạng riêng và link-local (như `127.0.0.1`, `10.x.x.x` và `169.254.169.254`), cùng các địa chỉ của chính máy chủ, đều bị từ chối. Panel kiểm tra lại ở mỗi lần chuyển hướng.
- Tên file lấy từ máy chủ nguồn hoặc từ URL. File đã có không bao giờ bị ghi đè: panel thêm ` (1)`, ` (2)` và tiếp tục như vậy.
- File thuộc về chủ sở hữu của thư mục, với quyền `0640`.

## Tìm kiếm {#search}

1. Mở thư mục cần tìm.
2. Gõ vào ô tìm kiếm (**Tìm trong thư mục này**) và nhấn Enter.
3. Trong hộp thoại, chỉnh ô **Tên có chứa**. Để tìm chữ bên trong file, đánh dấu **Tìm cả nội dung bên trong file** và điền **Đoạn chữ trong file**.
4. Chọn **Tìm**.

Việc tìm không phân biệt chữ hoa, chữ thường. Chọn một kết quả để mở thư mục chứa nó. Nếu là file văn bản, file cũng mở trong trình soạn thảo.

Các giới hạn giúp một lần tìm không làm máy chủ quá tải:

| Giới hạn | Giá trị |
|---|---|
| Số mục được xem | 20.000 |
| Số kết quả | 200 |
| Thời gian | 20 giây |
| Tìm nội dung | Bỏ qua file nhị phân và file lớn hơn 2 MB |
| Độ dài từ khóa | 200 ký tự |

Liên kết tượng trưng được liệt kê nhưng không bao giờ được đi theo. Khi tìm từ `/`, panel bỏ qua `/proc`, `/sys` và `/dev`. Khi chạm giới hạn, panel sẽ báo: hãy tìm trong thư mục nhỏ hơn hoặc dùng từ khóa cụ thể hơn.

## Nén và giải nén {#compress-and-extract}

### Nén {#compress}

1. Đánh dấu các file và thư mục cần nén.
2. Chọn **Nén** trên thanh lựa chọn.
3. Nhập **Tên file nén (.zip hoặc .tar.gz)** và chọn **OK**.

File nén được tạo trong thư mục hiện tại. Liên kết tượng trưng và file đặc biệt bị bỏ qua.

### Giải nén {#extract}

1. Mở menu của file nén và chọn **Giải nén**.
2. Ô nhập điền sẵn thư mục hiện tại. Đổi nó nếu muốn giải nén vào chỗ khác, rồi chọn **OK**.

Panel giải nén được file `.zip`, `.tar.gz`, `.tgz` và `.tar`:

- File đã có cùng tên sẽ bị ghi đè.
- Liên kết tượng trưng và file đặc biệt trong file nén bị bỏ qua.
- Không có gì được ghi qua liên kết tượng trưng: nếu một thư mục trong đường dẫn của file nén là liên kết tượng trưng trên máy chủ, việc giải nén dừng lại kèm thông báo, còn file mà file nén mang vào sẽ thay thế liên kết tượng trưng cùng tên thay vì ghi vào nơi nó trỏ tới. Trong thư mục của website, thư mục đích cũng không được là liên kết tượng trưng.
- Ở website có [file bị khóa](./website-protection#lock-a-website-s-files), mọi file và thư mục mà file nén tạo ra phải nằm trong thư mục được ghi.
- File nhận quyền `0644`, hoặc `0755` nếu vốn là file thực thi. Trong thư mục website, file thuộc về user của website; ở nơi khác, file thuộc về root.
- File nén có nội dung trên 20 GB hoặc hơn 500.000 file bị từ chối.

Nén và giải nén chạy dưới dạng tác vụ có log trực tiếp, nên vẫn tiếp tục khi bạn rời trang.

## Sao chép và di chuyển {#copy-and-move}

1. Đánh dấu các mục rồi chọn **Sao chép** hoặc **Di chuyển** trên thanh chọn. Một thanh hiện những gì bạn đã chọn và vẫn giữ nguyên khi bạn mở thư mục khác.
2. Mở thư mục đích và chọn **Sao chép vào đây** hoặc **Di chuyển vào đây**. Nút dấu X để hủy.
3. Nếu ở đó đã có mục trùng tên, panel hỏi cách xử lý:
   - **Bỏ qua**: giữ nguyên những gì đang có, các mục này không được chép sang;
   - **Thay thế**: mục đang có được chuyển vào thùng rác, có thể khôi phục lại;
   - **Giữ cả hai**: mục mới được đặt một tên chưa dùng, ví dụ `name (1)`.

Sao chép và di chuyển chạy thành tác vụ có log trực tiếp, nên vẫn tiếp tục nếu bạn rời trang. Quy tắc:

- Trong thư mục của website, bản sao thuộc user của website và giữ nguyên quyền và thời gian sửa đổi. Ngoài thư mục website, bản sao của root giữ nguyên cả chủ sở hữu.
- Liên kết tượng trưng được chép thành liên kết, không bao giờ bị đi theo. Trong thư mục của website, liên kết chỉ được chép khi nó trỏ vào bên trong thư mục đó. Các liên kết khác bị bỏ qua và ghi vào log.
- Trong thư mục của website, panel chỉ chép những gì user của website tự đọc được. File đồng thời là hard link tới file không thuộc website, như `/etc/shadow`, bị bỏ qua, FIFO và các file đặc biệt khác cũng vậy.
- Di chuyển trên cùng ổ đĩa chỉ là đổi tên. Di chuyển sang ổ đĩa khác sẽ chép rồi xóa bản gốc, và chỉ xóa khi đã chép đủ mọi thứ.
- Không thể sao chép hay di chuyển giữa thư mục của website và thư mục khác, hay chép một thư mục vào chính nó, cũng không thể di chuyển các thư mục riêng của website. Bản sao cần nhiều chỗ hơn phần còn trống trên ổ đĩa bị từ chối trước khi bắt đầu. Mỗi lần sao chép hay di chuyển nhận tối đa 1.000 mục đã chọn.

## Đổi tên hoặc di chuyển {#rename-or-move}

Mở menu của một mục và chọn **Đổi tên**, nhập tên mới rồi chọn **OK**. Tên mới được hiểu tương đối so với thư mục hiện tại, nên một đường dẫn như `old/index.html` hoặc `../index.html` sẽ di chuyển mục đó trong cùng website, hoặc trong cùng phần còn lại của máy chủ.

## Dung lượng thư mục {#folder-sizes}

Chọn **Dung lượng thư mục** trên thanh công cụ để đo thư mục hiện tại và từng thư mục bên trong. Khi đó cột **Dung lượng** hiện dung lượng của từng thư mục, và một dòng phía trên bảng hiện tổng cộng, cùng số file và thư mục. Để đo một thư mục, mở menu của nó và chọn **Tính dung lượng**.

- Dung lượng là chỗ các file chiếm trên ổ đĩa, tính như `du`: file có nhiều hard link chỉ tính một lần.
- Không bao giờ đi theo liên kết tượng trưng, và chỉ đo trên một ổ đĩa. Các điểm mount bên trong thư mục, như bind mount và ổ đĩa khác, được bỏ qua và nêu tên ở dòng phía trên bảng, nên không có gì bị tính hai lần. Khi đo từ `/`, panel cũng bỏ qua `/proc`, `/sys`, `/dev` và `/run`.
- Việc đo chạy với mức ưu tiên CPU thấp nhất và mức ưu tiên ổ đĩa thấp, mỗi lần một thư mục, và dừng sau 1.000.000 mục hoặc 30 giây. Khi đó dung lượng bắt đầu bằng `≥`.

Để xem thứ gì chiếm chỗ trên toàn máy chủ, hãy dùng [**Dung lượng đĩa**](./os#disk-usage) trên trang **Hệ thống**.

## Đổi quyền {#change-permissions}

Chọn giá trị quyền của một mục ở cột **Quyền**, hoặc mở menu của nó và chọn **Quyền**. Nhập giá trị mới ở hệ bát phân, ví dụ `0644` cho file hoặc `0755` cho thư mục, rồi chọn **OK**.

Giá trị tối đa là `0777`. Không đặt được bit setuid, setgid và sticky ở đây.

Cột **Chủ sở hữu** hiện chủ sở hữu và nhóm.

## Đổi chủ sở hữu {#change-the-owner}

Trong thư mục của website, các mục có thể thuộc user của website hoặc root:

1. Đánh dấu các mục rồi chọn **Chủ sở hữu** trên thanh chọn, hoặc mở menu của một mục và chọn **Chủ sở hữu**.
2. Chọn user của website hoặc **root**. Với thư mục, đánh dấu **Áp dụng cho mọi thứ bên trong thư mục** để đổi cả nội dung bên trong.
3. Chọn **Đổi chủ sở hữu**.

- Khi user của website là chủ sở hữu, PHP, ứng dụng của website và tài khoản SFTP sửa được các mục này. Các thư mục website cần ghi vào, như uploads và cache, cần như vậy.
- Khi **root** là chủ sở hữu, nhóm của website được giữ nguyên, nên website vẫn đọc được các mục khi quyền cho phép nhóm đọc, nhưng không sửa được.
- Liên kết tượng trưng chỉ đổi chính nó, không bao giờ đổi thứ nó trỏ tới. File đồng thời là hard link tới file không thuộc website được giữ nguyên, FIFO và các file đặc biệt khác cũng vậy.

Ngoài thư mục website, trình quản lý file không đổi chủ sở hữu. Hãy dùng [Terminal](./system#terminal) cho việc đó.

## Sửa chủ sở hữu và quyền {#fix-ownership-and-permissions}

Sau khi file được tải lên bằng root qua SSH, hoặc một plugin đặt `777` cho thư mục của nó, file của website có thể sai chủ sở hữu hoặc sai quyền. Ở bất kỳ thư mục nào của website, chọn **Sửa quyền** trên thanh công cụ rồi xác nhận bằng **Sửa**. Mọi thứ trong thư mục website được đặt lại chủ sở hữu và quyền như khi panel tạo một website mới:

| Mục | Quyền |
|---|---|
| Thư mục của website, `public` và `logs` | `750` |
| `tmp` | `700` |
| Thư mục khác | `750` |
| File | `640`, hoặc `750` với chương trình |
| `wp-config.php`, `.env`, và file chỉ user của website đọc được | `600` |

- User của website sở hữu mọi thứ, để PHP và tài khoản SFTP cập nhật được website. Web server đọc file qua nhóm của website. Ngoài ra không ai đọc được.
- Quyền ghi của nhóm và của người khác bị bỏ, nên thư mục uploads `777` thành `750`. File chỉ chủ sở hữu đọc được vẫn riêng tư, và file mà chủ sở hữu không có quyền ghi vẫn chỉ đọc, như `settings.php` của Drupal.
- Không bao giờ đi theo liên kết tượng trưng: liên kết chỉ đổi chủ sở hữu của chính nó. File đồng thời là hard link tới file không thuộc website, FIFO và các file đặc biệt khác được giữ nguyên và ghi vào log.
- Khi [file của website đang bị khóa](./website-protection#lock-a-website-s-files), panel mở khóa trong lúc sửa rồi khóa lại.
- Ứng dụng được cài bằng các phiên bản đầu của panel giữ dữ liệu container trong thư mục `data` của website. Thư mục đó được giữ nguyên.

Việc sửa chạy thành tác vụ có log trực tiếp. Với website lớn có thể mất vài phút.

## Xóa file và thùng rác {#delete-files-and-the-trash}

1. Đánh dấu các mục, hoặc mở menu của một mục, rồi chọn **Xóa**.
2. Mặc định các mục được chuyển vào thùng rác: chọn **Chuyển vào thùng rác**.
3. Để bỏ qua thùng rác, đánh dấu **Xóa vĩnh viễn (không qua thùng rác)** và chọn **Xóa vĩnh viễn**.

::: danger
Mục bị xóa vĩnh viễn, kể cả thư mục cùng toàn bộ nội dung, không thể lấy lại.
:::

### Khôi phục từ thùng rác {#restore-from-the-trash}

1. Mở một thư mục của website có file cần lấy lại, hoặc một thư mục bất kỳ ngoài các website với phần còn lại của máy chủ.
2. Chọn **Thùng rác**.
3. Chọn **Khôi phục** cạnh mục cần lấy lại.

Mỗi website có thùng rác riêng, còn phần còn lại của máy chủ dùng chung một thùng rác. Mục được trả về đúng đường dẫn cũ, cùng chủ sở hữu và quyền. Thư mục cha còn thiếu sẽ được tạo. Nếu hiện đã có thứ khác ở đường dẫn đó, việc khôi phục bị từ chối: hãy chuyển nó đi trước.

Trong thùng rác, bạn cũng có thể **Xóa** vĩnh viễn từng mục, hoặc chọn **Dọn sạch thùng rác**. Danh sách hiện 1.000 mục bị xóa gần đây nhất.

### Các mục được giữ bao lâu {#how-long-items-stay}

Các mục được giữ trong thùng rác **30 ngày**. Mỗi giờ panel kiểm tra một lần và xóa vĩnh viễn các mục cũ hơn.

- Thùng rác nằm ở `/var/lib/panel-trash/<domain>`, hoặc `/var/lib/panel-trash/_server` cho phần còn lại của máy chủ. Chỉ root đọc được, nên user của website không truy cập được file đã xóa của nó.
- Các mục trong thùng rác vẫn chiếm dung lượng ổ đĩa. Hãy xóa vĩnh viễn các file rất lớn.
- Một mục lớn hơn 1 GB nằm trên ổ đĩa khác với thùng rác thì không chuyển vào thùng rác được. Hãy xóa vĩnh viễn nó.
- Khi xóa một website, thùng rác của website đó cũng bị xóa.
