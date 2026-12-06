---
title: DNS
description: Quản lý bản ghi DNS của các zone ở Cloudflare, DigitalOcean, Hetzner, Vultr, Akamai (Linode), Amazon Route 53, Porkbun, Namecheap hoặc Gandi ngay trong panel, trỏ các tên của website về máy chủ này, thêm bản ghi MX, SPF và DMARC của nhà cung cấp email, và xóa bộ nhớ đệm của Cloudflare.
---

# DNS {#dns}

Nefo không chạy máy chủ DNS. Nefo quản lý bản ghi của tên miền ngay tại nơi đang lưu DNS của nó, qua API của nhà cung cấp DNS: thêm, sửa và xóa bản ghi, trỏ các tên của website về máy chủ này sau khi cho bạn xem trước, thêm bản ghi MX, SPF và DMARC của nhà cung cấp email, xác thực chứng chỉ qua DNS, và xóa bộ nhớ đệm của Cloudflare.

Bạn kết nối các nhà cung cấp DNS ở **Cài đặt** → **Nhà cung cấp DNS**. Sau đó:

- trang **DNS**, trong nhóm **Lưu trữ** ở menu bên trái, liệt kê các zone của mọi tài khoản cùng bản ghi của chúng, thêm, sửa, xóa bản ghi, và xóa bộ nhớ đệm của Cloudflare;
- nút **Trỏ DNS về đây…** ở tab **Tên miền** của website trỏ các tên của website về máy chủ này chỉ trong một bước;
- nút **Cài đặt email** ở trang DNS thêm bản ghi MX, SPF và DMARC của một nhà cung cấp email;
- chứng chỉ wildcard được xác thực qua chính các tài khoản này: xem [Chứng chỉ SSL](./ssl#wildcard-certificates-through-cloudflare-dns).

Nefo chỉ gọi API của nhà cung cấp khi bạn dùng một trong các tính năng trên, và thông tin xác thực không bao giờ xuất hiện trong nhật ký hay thông báo của panel.

## Nhà cung cấp DNS {#dns-providers}

| Nhà cung cấp | Thông tin xác thực | TTL ngắn nhất | Proxy và bộ nhớ đệm |
|---|---|---|---|
| Cloudflare | **API token** | 1 phút | Có |
| DigitalOcean | **API token** | 1 phút | Không |
| Hetzner | **API token** | 1 phút | Không |
| Vultr | **API key** | 2 phút | Không |
| Akamai (Linode) | **API token** | 5 phút | Không |
| Amazon Route 53 | **Access key ID** và **Secret access key** | 1 phút | Không |
| Porkbun | **API key** và **Secret API key** | 10 phút | Không |
| Namecheap | **API user**, **API key** và **Client IP** | 1 phút | Không |
| Gandi | **API token** | 5 phút | Không |

::: tip Các nhà cung cấp đã được kiểm thử thế nào
Cloudflare hoạt động như ở các phiên bản Nefo trước. Tám nhà cung cấp còn lại là mới: chúng được xây dựng theo tài liệu API mà từng nhà cung cấp công bố, và được kiểm thử với các máy chủ thử nghiệm trả lời đúng như tài liệu đó mô tả, chứ không phải với tài khoản thật. Nếu một nhà cung cấp trả lời theo cách Nefo không lường trước, thông báo lỗi sẽ trích nguyên văn câu trả lời của chính nhà cung cấp.
:::

### Thêm tài khoản {#add-an-account}

1. Mở **Cài đặt**, rồi tab **Nhà cung cấp DNS**.
2. Bấm **Thêm nhà cung cấp** và chọn nhà cung cấp. Hộp thoại cho biết nơi tạo thông tin xác thực và các quyền cần có, kèm liên kết tới trang của nhà cung cấp.
3. Tùy chọn: nhập **Nhãn (tùy chọn)**, ví dụ `Shop`, để phân biệt hai tài khoản của cùng một nhà cung cấp.
4. Dán thông tin xác thực rồi bấm **Kiểm tra và lưu**.

Trước khi lưu, Nefo hỏi nhà cung cấp xem thông tin xác thực có dùng được không. Giá trị bí mật không bao giờ hiện lại: danh sách chỉ hiện vài ký tự cuối, và [khóa API](./api) của chính panel chỉ có quyền đọc thì không thấy chút thông tin xác thực nào. Để sửa một tài khoản, bấm biểu tượng bút chì: đổi nhãn, hoặc tích **Thay thông tin xác thực**. Nút **Kiểm tra** liệt kê các zone mà tài khoản thấy được. Xóa một tài khoản chỉ khiến Nefo quên nó; ở nhà cung cấp không có gì thay đổi.

Bạn lưu được tối đa 20 tài khoản, của cùng một nhà cung cấp hoặc của nhiều nhà cung cấp khác nhau. Mỗi tên miền dùng tài khoản có zone chứa nó: với `shop.example.com`, zone `shop.example.com` ở một tài khoản được ưu tiên hơn `example.com` ở tài khoản khác. Khi hai tài khoản cùng có một zone, chứng chỉ xác thực qua DNS và **Trỏ DNS về đây…** dùng tài khoản mà ở đó zone đang hoạt động, và trong số đó là tài khoản được lưu trước (đứng trên trong danh sách). Khi đó trang DNS cảnh báo phía trên zone đó là tài khoản nào, và nút **Kiểm tra** cũng nêu tên những zone như vậy. Nếu name server của tên miền là của tài khoản kia, hãy xóa bản sao cũ của zone ở nhà cung cấp của nó, hoặc xóa tài khoản đó ở đây.

::: tip Cập nhật từ Nefo 0.26 hoặc cũ hơn
API token Cloudflare bạn đã lưu ở **Cài đặt** → **Cloudflare** sẽ thành tài khoản đầu tiên trong **Nhà cung cấp DNS** khi bạn cập nhật. Bạn không cần làm gì: trang DNS, **Trỏ DNS về đây…** và việc gia hạn chứng chỉ xác thực qua DNS vẫn chạy như trước.
:::

### Cloudflare {#the-api-token}

Một API token dùng cho mọi việc. Token cần các quyền sau, cho những zone (tên miền) bạn dùng trên máy chủ này:

| Quyền | Dùng để |
|---|---|
| Zone → DNS → Edit | Liệt kê, thêm, sửa và xóa bản ghi, **Trỏ DNS về đây…**, và xác thực chứng chỉ qua DNS. |
| Zone → Zone → Read | Liệt kê các zone kèm trạng thái và gói. Thiếu quyền này, danh sách zone có thể trống, hoặc Cloudflare từ chối liệt kê các zone. |
| Zone → Cache Purge → Purge | Nút **Xóa bộ nhớ đệm** ở trang DNS. |

1. Trong trang quản trị Cloudflare, mở **My Profile → API Tokens → Create Token**.
2. Bắt đầu từ mẫu **Edit zone DNS**. Mẫu này có sẵn quyền Zone → DNS → Edit.
3. Bấm **+ Add more** và thêm Zone → Zone → Read cùng Zone → Cache Purge → Purge.
4. Ở mục **Zone Resources**, chọn các zone bạn dùng ở đây, hoặc mọi zone của tài khoản.
5. Tạo token, sao chép, rồi lưu vào Nefo: **Cài đặt** → **Nhà cung cấp DNS** → **Thêm nhà cung cấp** → **Cloudflare** → **Kiểm tra và lưu**.

Khi token thiếu quyền, Nefo nói rõ quyền nào, ví dụ: "Cloudflare từ chối: API token thiếu quyền Zone → DNS → Edit cho zone này." Hãy sửa token trên Cloudflare (**My Profile → API Tokens**, rồi **Edit** cạnh token), thêm quyền cho zone và lưu. Sửa token không làm đổi giá trị của nó, nên không cần thay gì trong Nefo. Nếu bạn đã xóa hoặc đổi (roll) token, hãy lưu token mới bằng **Thay thông tin xác thực**.

### DigitalOcean {#digitalocean}

Trong DigitalOcean, mở **API → Tokens → Generate New Token**. Cấp cho token **Full Access**, hoặc các custom scope `domain:create`, `domain:read`, `domain:update` và `domain:delete`. Các tên miền phải được thêm ở **Networking → Domains**.

### Hetzner {#hetzner}

DNS của Hetzner đã chuyển sang Hetzner Console. Hãy mở project chứa các zone DNS của bạn, vào **Security → API tokens**, và tạo token có quyền **Read & Write**. Token của DNS Console cũ (`dns.hetzner.com`) không còn dùng được. Chỉ zone chính (primary) được liệt kê.

### Vultr {#vultr}

Trong Vultr, mở **Account → API**, bật API và sao chép key. Nếu mục **Access Control** có liệt kê địa chỉ, hãy thêm địa chỉ IP công khai của máy chủ này, nếu không Vultr sẽ từ chối với lỗi "Unauthorized IP address". Key của sub-user cần có quyền DNS.

### Akamai (Linode) {#akamai-linode}

Trong Akamai Cloud Manager, mở **Profile → API Tokens → Create a Personal Access Token**, và đặt **Domains** là **Read/Write**. Chỉ tên miền chính (primary, hay master) được liệt kê: tên miền phụ (secondary) là bản sao từ máy chủ khác.

### Amazon Route 53 {#amazon-route-53}

Tạo một IAM user có access key, và cho phép user đó các action sau:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    { "Effect": "Allow", "Action": ["route53:ListHostedZones", "route53:ListResourceRecordSets"], "Resource": "*" },
    { "Effect": "Allow", "Action": "route53:ChangeResourceRecordSets", "Resource": "arn:aws:route53:::hostedzone/*" }
  ]
}
```

Để chỉ cho sửa một số zone, hãy thay `hostedzone/*` bằng ID của chúng. Private hosted zone không được liệt kê. Bản ghi alias và bản ghi có routing policy (weighted, latency, failover…) được liệt kê nhưng không sửa được: hãy dùng AWS console cho chúng.

### Porkbun {#porkbun}

Tạo API key trong Porkbun ở **Account → API Access**. Sau đó bật **API ACCESS** cho từng tên miền (**Domain Management** → tên miền → **Details**), hoặc bật cho mọi tên miền (opt in). Tên miền chưa bật quyền truy cập API được liệt kê với trạng thái "API access off", và không đọc được bản ghi của nó. Nếu key bị giới hạn, hãy cho phép địa chỉ IP của máy chủ này, các tên miền, cùng quyền đọc và quyền DNS.

### Namecheap {#namecheap}

API của Namecheap có vài điều kiện:

- bật quyền truy cập API ở **Profile → Tools → Namecheap API Access**. Namecheap chỉ cho phép với tài khoản có ít nhất 20 tên miền, số dư ít nhất 50 USD, hoặc đã chi 50 USD trong 2 năm gần nhất;
- đưa địa chỉ IPv4 công khai của máy chủ này vào whitelist ở đó, và nhập đúng địa chỉ đó vào ô **Client IP**. Địa chỉ IPv6 không được chấp nhận;
- các tên miền phải dùng DNS của chính Namecheap (BasicDNS hoặc PremiumDNS).

API của Namecheap chỉ đọc và ghi toàn bộ danh sách host của tên miền một lần, nên mỗi thay đổi đều gửi lại cả danh sách. Hãy sửa trong trang quản trị của Namecheap hoặc trong Nefo, đừng sửa ở cả hai nơi cùng lúc.

### Gandi {#gandi}

Trong Gandi, mở **Organizations** → tổ chức sở hữu các tên miền → **Personal Access Tokens**, và tạo token có quyền "Manage domain name technical configurations". Các tên miền phải dùng Gandi LiveDNS. Token hết hạn sau 7 ngày đến 1 năm: hãy lưu token mới bằng **Thay thông tin xác thực** trước khi hết hạn.

## Trang DNS {#the-dns-page}

Mỗi lần trang hiện một zone. Khi có nhiều zone, hãy chọn zone trong danh sách ở trên cùng, được nhóm theo tài khoản. Bên cạnh là nhà cung cấp và tài khoản, trạng thái của zone (**Đang hoạt động**, hoặc một trạng thái như **Đang chờ** khi name server của tên miền chưa phải của nhà cung cấp) và, với Cloudflare, gói của zone. Khi không liệt kê được các zone của một tài khoản, ví dụ vì token của nó đã bị xóa, trang báo điều đó phía trên zone và vẫn hiện các zone của những tài khoản khác.

Bảng liệt kê các bản ghi của zone: **Loại**, **Tên** (`@` là chính zone, `www` là `www.example.com`), **Nội dung**, **Proxy** (chỉ với zone Cloudflare) và **TTL**. Bạn có thể lọc theo loại, hoặc tìm theo tên và nội dung. Zone có hơn 5.000 bản ghi chỉ hiện 5.000 bản ghi đầu; hãy dùng trang quản trị của nhà cung cấp cho phần còn lại.

Nefo thêm và sửa được bản ghi A, AAAA, CNAME, TXT, MX và CAA. Các loại khác, như NS hay SRV, được liệt kê kèm chữ "trên Cloudflare" (hoặc tên nhà cung cấp của zone): hãy sửa chúng trong trang quản trị của nhà cung cấp.

### Thêm hoặc sửa bản ghi {#add-or-change-a-record}

Bấm **Thêm bản ghi**, hoặc **Sửa** ở dòng của bản ghi. Không đổi được loại của bản ghi: hãy xóa nó rồi thêm bản ghi mới. Nefo kiểm tra bản ghi trước khi gửi sang nhà cung cấp:

| Loại | Cần nhập |
|---|---|
| A | Một địa chỉ IPv4, ví dụ `203.0.113.10`. |
| AAAA | Một địa chỉ IPv6, ví dụ `2001:db8::10`. |
| CNAME | Tên máy mà tên này là bí danh của nó, ví dụ `example.com`. Không được trỏ về chính tên của nó. |
| TXT | Một dòng chữ, tối đa 2.048 ký tự: chữ thường (được tự tách thành các chuỗi 255 ký tự), hoặc các `"chuỗi trong ngoặc kép"` dài tối đa 255 ký tự mỗi chuỗi. Hãy đặt cả giá trị trong ngoặc kép hoặc không dùng ngoặc kép. |
| MX | Tên máy chủ thư, ví dụ `mail.example.com`, và **Độ ưu tiên** từ 0 đến 65535 (số nhỏ hơn được thử trước). |
| CAA | Một **Tag**: `issue` hoặc `issuewild` kèm tên miền của CA, ví dụ `letsencrypt.org` (`;` là không cho CA nào), hoặc `iodef` kèm địa chỉ `mailto:` hay `https://`. **Cờ (flags)** là 0, hoặc 128 cho critical. |

**TTL** là **Tự động** hoặc một thời gian cố định, từ TTL ngắn nhất của nhà cung cấp (xem [Nhà cung cấp DNS](#dns-providers)) đến 1 ngày. Ở Cloudflare, Hetzner, Akamai và Porkbun, **Tự động** là giá trị mặc định riêng của nhà cung cấp; ở các nhà cung cấp khác, đó là một TTL cố định được ghi ngay bên cạnh, ví dụ "Tự động (30 phút)".

Một số nhà cung cấp lưu các bản ghi cùng tên và cùng loại thành một tập (Route 53, Hetzner, Gandi). Nefo vẫn hiện mỗi giá trị thành một dòng riêng, và sửa một giá trị thì các giá trị khác của tập được giữ nguyên.

### Qua proxy hay Chỉ DNS {#proxied-or-dns-only}

Ở Cloudflare, bản ghi A, AAAA và CNAME có thể **Qua proxy** (đám mây màu cam của Cloudflare): khách truy cập tới Cloudflare, Cloudflare chuyển tiếp yêu cầu web tới địa chỉ đó và giấu địa chỉ đi. Bản ghi qua proxy luôn dùng TTL tự động. **Chỉ DNS** (đám mây xám) trả lời thẳng bằng địa chỉ. Các loại bản ghi khác luôn là Chỉ DNS. Các nhà cung cấp khác không có proxy, nên bản ghi của họ luôn là Chỉ DNS, và cột cùng công tắc **Proxy** không hiện với các zone của họ.

Proxy của Cloudflare chỉ chuyển tiếp HTTP và HTTPS ở cổng 80 và 443 (cùng vài cổng khác). Mọi thứ khác hãy để Chỉ DNS: SSH, thư, và panel.

::: warning Để tên của panel ở chế độ Chỉ DNS
Nếu bạn mở panel qua một tên như `panel.example.com`, hãy để bản ghi đó ở chế độ **Chỉ DNS**. Proxy của Cloudflare không chuyển tiếp cổng của panel, nên khi bật đám mây màu cam, panel không còn mở được qua tên đó nữa. Trang DNS và **Trỏ DNS về đây…** sẽ cảnh báo khi bản ghi này đang qua proxy.
:::

## Trỏ website về máy chủ này {#point-a-website-to-this-server}

1. Mở **Website**, rồi tab **Tên miền** của website.
2. Ở phần **DNS tại nhà cung cấp DNS của bạn**, bấm **Trỏ DNS về đây…**.
3. Kiểm tra địa chỉ và các lựa chọn:
   - **Địa chỉ IPv4 công khai của máy chủ**, đọc từ các card mạng của máy chủ;
   - **Thêm cả địa chỉ IPv6 (AAAA)**, được tích sẵn khi máy chủ có địa chỉ IPv6 công khai;
   - **Qua proxy của Cloudflare (đám mây màu cam)**, chỉ hiện khi có tên thuộc một zone Cloudflare.
4. Đọc bản xem trước: với mỗi tên và loại bản ghi là bản ghi **Hiện tại** và **Sau khi đổi**, đánh dấu **mới**, **thay đổi**, **xóa** hoặc **giữ nguyên**. Khi các tên thuộc zone của nhiều tài khoản, mỗi tên có ghi tài khoản của nó.
5. Bấm **Áp dụng**.

Nefo chỉ sửa bản ghi của các tên thuộc website, tức tên miền chính và các tên miền phụ; bản ghi của tên khác không bao giờ bị động tới. Bản ghi của mỗi tên được sửa ở tài khoản có zone chứa tên đó. Với mỗi tên:

- một bản ghi A trỏ về máy chủ này: bản ghi A có sẵn được cập nhật, hoặc một bản ghi mới được tạo, và các bản ghi A khác của tên đó bị xóa;
- khi có IPv6, bản ghi AAAA cũng được xử lý như vậy. Khi không có, bản ghi AAAA trỏ về máy chủ khác bị xóa, vì khách dùng IPv6 và Let's Encrypt sẽ tới máy chủ kia thay vì máy chủ này;
- bản ghi CNAME được thay bằng bản ghi A, trừ khi nó trỏ về một tên khác của website (`www` → `example.com` được giữ nguyên);
- tên không thuộc zone nào trong các tài khoản của bạn thì không bị động tới, và bản xem trước liệt kê chúng.

Khi bạn bấm **Áp dụng**, Nefo tính lại các thay đổi. Nếu bản ghi ở nhà cung cấp đã đổi từ lúc xem trước, không có gì bị sửa và Nefo hiện bản xem trước mới: "Bản ghi ở nhà cung cấp DNS đã thay đổi từ lúc xem trước."

Nếu máy chủ nằm sau NAT và chỉ có địa chỉ IPv4 nội bộ, Nefo báo "Không tìm thấy địa chỉ IPv4 công khai trên các card mạng của máy chủ". Hãy nhập địa chỉ công khai dẫn tới máy chủ. Nefo không hỏi dịch vụ bên ngoài nào để tìm địa chỉ này.

### Let's Encrypt khi bật đám mây màu cam {#let-s-encrypt-behind-the-orange-cloud}

Let's Encrypt kiểm tra website qua HTTP thường. Khi bật proxy, tùy chọn **Always Use HTTPS** của Cloudflare (**SSL/TLS → Edge Certificates**) trả lời bước kiểm tra đó bằng một lệnh chuyển hướng trước khi nó tới máy chủ, và việc xin chứng chỉ thất bại. Hãy chọn một trong hai cách:

- tắt **Always Use HTTPS** trên Cloudflare, và bật [Chuyển HTTP sang HTTPS](./ssl#redirect-http-to-https) trong Nefo thay cho nó; hoặc
- tích **Xác thực qua DNS** ở tab **SSL / HTTPS** của website, và giữ nguyên cài đặt của Cloudflare.

Khi website đã có chứng chỉ, hãy đặt chế độ mã hóa **SSL/TLS** của Cloudflare là **Full (strict)**. Với **Flexible**, Cloudflare kết nối tới máy chủ qua HTTP, và **Chuyển HTTP sang HTTPS** lại đẩy nó về HTTPS, thành một vòng lặp chuyển hướng.

## Làm sao thiết lập bản ghi DNS cho email? {#set-up-email-records}

Nefo không lưu hộp thư (xem [Thư và cảnh báo](./mail-alerts)). Nếu email của bạn đặt ở Google Workspace, Microsoft 365, Zoho Mail hoặc một nhà cung cấp khác, hoặc được Cloudflare Email Routing chuyển tiếp, Nefo có thể thêm các bản ghi DNS mà nhà cung cấp cần, ở bất kỳ nhà cung cấp DNS nào nêu trên:

| Bản ghi | Tác dụng |
|---|---|
| MX | Cho biết máy chủ nào nhận thư của tên miền. |
| SPF (một bản ghi TXT) | Cho biết máy chủ nào được phép gửi thư thay tên miền. |
| DMARC (một bản ghi TXT ở `_dmarc`) | Cho máy chủ nhận biết phải làm gì với thư không qua được bước kiểm tra SPF và DKIM, và gửi báo cáo về đâu. |
| DKIM (một bản ghi TXT hoặc CNAME) | Công bố khóa mà nhà cung cấp dùng để ký thư. |

Không có gì thay đổi cho đến khi bạn đã xem danh sách thay đổi và áp dụng nó.

1. Mở **DNS** và chọn zone.
2. Bấm **Cài đặt email**.
3. Ở mục **Nhà cung cấp email**, chọn **Google Workspace**, **Microsoft 365**, **Zoho Mail**, **Cloudflare Email Routing** hoặc **Nhà cung cấp khác**. **Cloudflare Email Routing** chỉ có với các zone ở Cloudflare.
4. Tùy chọn: ở ô **Tên miền email**, nhập một tên trong zone, ví dụ `mail` cho `mail.example.com`. Để trống nếu dùng chính zone.
5. Tùy chọn: nhập **Địa chỉ nhận báo cáo DMARC (không bắt buộc)**, và dán bản ghi DKIM nếu bạn đã có (xem bên dưới).
6. Bấm **Xem các thay đổi**. Bảng liệt kê từng bản ghi với giá trị **Hiện tại** và **Sau khi đổi**, và việc sẽ xảy ra với nó: mới, thay đổi, xóa, giữ nguyên, hoặc nhà cung cấp khác.
7. Bấm nút áp dụng, ví dụ **Áp dụng 4 thay đổi**.

Nếu bạn sửa một ô sau khi xem trước, hãy bấm **Xem trước lại** trước khi áp dụng. Nếu bản ghi ở nhà cung cấp đã đổi trong lúc đó, Nefo từ chối và hiện bản xem trước mới.

### Mỗi nhà cung cấp nhận những gì {#what-each-provider-gets}

| Nhà cung cấp | Bản ghi MX | SPF include |
|---|---|---|
| **Google Workspace** | `smtp.google.com`, độ ưu tiên 1 | `include:_spf.google.com` |
| **Microsoft 365** | `example-com.mail.protection.outlook.com` (tên miền của bạn, dấu chấm đổi thành dấu gạch ngang), độ ưu tiên 0 | `include:spf.protection.outlook.com` |
| **Zoho Mail** | `mx.zoho.com` (10), `mx2.zoho.com` (20), `mx3.zoho.com` (50), với tên miền của **Trung tâm dữ liệu Zoho** đã chọn: zoho.com, zoho.eu, zoho.in hoặc zoho.com.au | `include:zohomail.com`, hoặc `zohomail.eu`, `zohomail.in`, `zohomail.com.au` |
| **Cloudflare Email Routing** | `route1.mx.cloudflare.net`, `route2.mx.cloudflare.net`, `route3.mx.cloudflare.net` | `include:_spf.mx.cloudflare.net` |
| **Nhà cung cấp khác** | Các máy chủ bạn nhập ở mục **Máy chủ thư (MX)**, tối đa 5, mỗi máy chủ có một độ ưu tiên | Tên miền ở ô **SPF include (không bắt buộc)** và các địa chỉ ở ô **Địa chỉ gửi thư (không bắt buộc)**; nếu không có cả hai thì là `mx` |

Một vài chi tiết:

- **Google Workspace**: nếu zone đã có các bản ghi MX cũ của Google (`aspmx.l.google.com` và các bản ghi khác), Nefo giữ chúng và không thêm gì.
- **Microsoft 365**: Microsoft cấp cho mỗi tên miền một máy chủ MX riêng. Hãy so giá trị trong bản xem trước với giá trị mà Microsoft 365 admin center hiện cho tên miền. Nếu khác, hãy chọn **Nhà cung cấp khác** và nhập giá trị đó. Bản ghi MX đã trỏ về Microsoft 365 được giữ nguyên.
- **Zoho Mail**: chọn trung tâm dữ liệu có địa chỉ mà bạn dùng để đăng nhập. Với một trung tâm dữ liệu Zoho khác, hãy chọn **Nhà cung cấp khác** và nhập các giá trị Zoho đưa ra.
- **Cloudflare Email Routing**: thư chỉ về tới sau khi bạn bật Email Routing cho zone trong trang quản trị Cloudflare và thêm một địa chỉ nhận ở đó. Các bản ghi định tuyến có sẵn của Cloudflare giữ nguyên độ ưu tiên mà Cloudflare đã đặt.

### SPF: luôn chỉ một bản ghi {#spf-always-one-record}

Một tên miền phải có đúng một bản ghi SPF; có hai bản ghi thì bước kiểm tra SPF sẽ lỗi. Nefo không bao giờ thêm bản ghi thứ hai:

- Nếu zone đã có bản ghi SPF, Nefo giữ mọi thứ trong đó, thêm include của nhà cung cấp, và giữ phần kết thúc của bản ghi (`-all`, `~all` hoặc `?all`). Bản ghi không có phần kết thúc sẽ được thêm `~all`.
- Nếu zone có nhiều bản ghi SPF, Nefo gộp chúng thành một: sửa bản ghi đầu tiên và xóa các bản ghi còn lại.
- Nếu bạn đã thiết lập SMTP relay ở **Cài đặt** → **Email**, bản ghi SPF cũng cho phép nhà cung cấp của relay (ví dụ `include:sendgrid.net` cho SendGrid, `include:mailgun.org` cho Mailgun, `include:amazonses.com` cho Amazon SES), để thư mà website gửi đi qua được bước kiểm tra. Bản xem trước có ghi rõ điều này.
- Bản ghi SPF cần hơn 10 lượt tra cứu DNS (`include`, `a`, `mx`, `ptr`, `exists`, `redirect`) sẽ bị lỗi ở nhiều máy chủ nhận. Bản xem trước sẽ cảnh báo bạn; hãy bỏ các include không còn dùng.

### Bản ghi MX của nhà cung cấp khác {#mx-records-of-another-provider}

Bản ghi MX trỏ tới nhà cung cấp khác được đánh dấu "nhà cung cấp khác". Thư sẽ bị chia cho cả hai nhà cung cấp, nên phải xóa các bản ghi này: tích **Thay các bản ghi MX hiện có** để xóa chúng. Nefo từ chối áp dụng thay đổi cho đến khi bạn tích ô này, hoặc tự xóa các bản ghi đó.

::: warning
Nhà cung cấp cũ không nhận được thư nữa ngay khi bản ghi MX của nó bị xóa. Hãy chuyển hộp thư đi trước.
:::

### DMARC {#dmarc}

Nefo thêm `v=DMARC1; p=none` ở `_dmarc`, kèm `rua=mailto:` và địa chỉ của bạn khi bạn nhập **Địa chỉ nhận báo cáo DMARC (không bắt buộc)**. Với `p=none`, không thư nào bị từ chối: máy chủ nhận chỉ gửi báo cáo. Khi báo cáo cho thấy mọi thư của bạn đều qua được, bạn có thể đặt chính sách chặt hơn (`p=quarantine`, rồi `p=reject`) bằng cách sửa bản ghi ở trang DNS.

Nếu zone đã có bản ghi DMARC, Nefo để nguyên nó.

### DKIM {#dkim}

Khóa DKIM do nhà cung cấp email tạo, nên Nefo không tạo được. Ở mục **Chữ ký DKIM**, hộp thoại cho biết chỗ lấy khóa ở nhà cung cấp của bạn:

- **Google Workspace**: trong Google Admin console, mở Apps → Google Workspace → Gmail → Authenticate email, rồi tạo bản ghi mới. Tên của bản ghi là `google._domainkey` và loại là TXT.
- **Microsoft 365**: trong Microsoft Defender portal, mở cài đặt DKIM của tên miền. Microsoft đưa ra hai bản ghi CNAME, `selector1._domainkey` và `selector2._domainkey`; hộp thoại có một dòng cho mỗi bản ghi.
- **Zoho Mail**: trong Zoho Mail Admin Console, mở cài đặt DKIM của tên miền và thêm một selector. Nhập tên selector theo sau là `._domainkey`, và giá trị TXT.
- **Cloudflare Email Routing** không cần bản ghi DKIM ở đây: Cloudflare tự thêm những gì cần khi bạn bật Email Routing.
- **Nhà cung cấp khác**: hãy hỏi nhà cung cấp bản ghi DKIM của họ.

Dán **Tên bản ghi** và **Giá trị**, chọn **Loại** (TXT hoặc CNAME), rồi xem trước. Một tên như `google._domainkey` nằm dưới tên miền email; tên đầy đủ cũng được chấp nhận. Bản ghi DKIM cùng tên sẽ bị thay. Để trống giá trị nếu muốn thêm bản ghi DKIM sau: khi đã có, hãy chạy lại **Cài đặt email** với cùng nhà cung cấp. Sau đó hoàn tất thiết lập ở nhà cung cấp (Google: **Start authentication**; Microsoft và Zoho: bật DKIM hoặc xác minh nó).

Chạy lại **Cài đặt email** không gây hại gì: bản ghi đã đúng sẽ hiện là "giữ nguyên".

Mọi bản ghi mà Nefo thêm, sửa hoặc xóa đều được ghi vào nhật ký hoạt động, như các thay đổi DNS khác.

## Xóa bộ nhớ đệm Cloudflare {#purge-cloudflare-s-cache}

Khi bật proxy, Cloudflare giữ bản sao các tệp của bạn. Sau khi sửa chúng, hãy bấm **Xóa bộ nhớ đệm** ở trang DNS (chỉ với zone Cloudflare):

- **Toàn bộ** xóa hết bộ nhớ đệm của Cloudflare cho cả zone. Sau đó Cloudflare tải lại mọi tệp từ máy chủ, nên website có thể chậm hơn trong vài phút;
- **Các URL này** xóa tối đa 30 địa chỉ của zone mỗi lần, mỗi dòng một địa chỉ, ví dụ `https://example.com/style.css`.

Đây là bộ nhớ đệm của Cloudflare, không phải [bộ nhớ đệm trang](./websites#page-cache) của website trên máy chủ này.

## Nhật ký hoạt động {#activity-log}

Mọi thay đổi đều được ghi vào nhật ký hoạt động (**Tài khoản** → **Hoạt động gần đây**): "Thêm bản ghi DNS", "Sửa bản ghi DNS", "Xóa bản ghi DNS" và "Xóa bộ nhớ đệm Cloudflare", kèm loại, tên và nội dung của bản ghi. **Trỏ DNS về đây…** ghi lại từng bản ghi nó thay đổi. Việc thêm, sửa và xóa một tài khoản trong **Nhà cung cấp DNS** cũng được ghi lại ("Thêm tài khoản nhà cung cấp DNS"), kèm nhà cung cấp và nhãn, không bao giờ kèm thông tin xác thực.

## Tốn bao nhiêu tài nguyên {#what-it-costs}

Không có gì chạy nền cho DNS: không daemon nào, không tốn bộ nhớ khi bạn không dùng. Panel chỉ gửi yêu cầu tới nhà cung cấp khi bạn mở trang DNS, xem trước hoặc áp dụng thay đổi, kiểm tra một tài khoản, hoặc lấy chứng chỉ qua DNS. Thông tin xác thực được lưu trong database của panel, chỉ root đọc được.

## Các thông báo {#messages}

| Thông báo | Cách xử lý |
|---|---|
| `Chưa kết nối nhà cung cấp DNS nào.` | Thêm một tài khoản ở **Cài đặt** → **Nhà cung cấp DNS**. |
| `Cloudflare từ chối: API token thiếu quyền …` | Thêm quyền được nêu vào token: xem [Cloudflare](#the-api-token). |
| `Cloudflare không chấp nhận token này.` | Token sai, hết hạn hoặc đã bị xóa. Hãy tạo token mới. |
| `Nhà cung cấp DNS không chấp nhận thông tin xác thực (…)` | Thông tin xác thực sai, hết hạn hoặc đã bị xóa. Hãy tạo thông tin mới và dùng **Thay thông tin xác thực**. |
| `Nhà cung cấp DNS từ chối (…): thông tin xác thực thiếu quyền.` | Cấp cho thông tin xác thực các quyền nêu trong phần của nhà cung cấp ở trên, cùng tên miền nếu thông tin xác thực chỉ dùng được cho một số tên miền, hoặc tạo thông tin xác thực mới. |
| `Nhà cung cấp DNS từ chối yêu cầu từ địa chỉ IP của máy chủ này (…)` | Cho phép địa chỉ IP công khai của máy chủ này dùng API ở nhà cung cấp: ở mục **Access Control** của Vultr, trong các giới hạn của key Porkbun, hoặc trong whitelist của Namecheap. |
| `Namecheap không chấp nhận API user và API key (…)` | Kiểm tra lại cả hai, và kiểm tra quyền truy cập API đã được bật: xem [Namecheap](#namecheap). |
| `Không tên nào trong số này thuộc một zone trong các tài khoản nhà cung cấp DNS của bạn` | Thêm tài khoản đang quản lý DNS của tên miền, hoặc (với Cloudflare) thêm zone vào mục **Zone Resources** của token, hoặc tạo bản ghi ở nơi đang quản lý DNS của tên miền. |
| `Cloudflare chưa trả lời cho example.com (pending).` | Đổi name server của tên miền ở nhà đăng ký sang hai name server mà nhà cung cấp đưa ra. |
| `Quyền truy cập API của Porkbun đang tắt …` | Bật **API ACCESS** cho tên miền trong Porkbun, hoặc bật cho mọi tên miền (opt in). |
| `example.com cũng có trong …` | Zone có trong hai tài khoản: xem [Thêm tài khoản](#add-an-account). |
| `Nhà cung cấp DNS này chỉ chấp nhận TTL từ … giây trở lên.` | Chọn TTL dài hơn, hoặc **Tự động**. |
| `Cloudflare từ chối: …` hoặc `Nhà cung cấp DNS trả về lỗi: …` | Thông báo của chính nhà cung cấp, ví dụ khi một bản ghi CNAME và một bản ghi A trùng tên. |
