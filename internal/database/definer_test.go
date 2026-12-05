package database

import (
	"bytes"
	"io"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

// rewriteDefiners runs s through the rewriter, reading it in pieces of
// every size from 1 byte up, and checks that they all give the same result.
func rewriteDefiners(t *testing.T, s string) (string, int) {
	t.Helper()
	f := newDefinerRewriter(strings.NewReader(s))
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	want := string(b)
	for _, r := range []io.Reader{
		iotest.OneByteReader(strings.NewReader(s)),
		iotest.HalfReader(strings.NewReader(s)),
		iotest.DataErrReader(strings.NewReader(s)),
	} {
		got, err := io.ReadAll(newDefinerRewriter(r))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("read in pieces:\n%q\nat once:\n%q", got, want)
		}
	}
	// Small reads by the client, too.
	var out bytes.Buffer
	r := newDefinerRewriter(strings.NewReader(s))
	buf := make([]byte, 3)
	for {
		n, err := r.Read(buf)
		out.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if out.String() != want {
		t.Fatalf("read 3 bytes at a time:\n%q\nwant:\n%q", out.String(), want)
	}
	return want, int(f.rewritten.Load())
}

func TestDefinerRewritten(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		// Routines as mysqldump, mariadb-dump and phpMyAdmin write them.
		{"CREATE DEFINER=`root`@`localhost` PROCEDURE `p`()\nBEGIN\nSELECT 1;\nEND ;;",
			"CREATE DEFINER=CURRENT_USER PROCEDURE `p`()\nBEGIN\nSELECT 1;\nEND ;;"},
		{"CREATE DEFINER=`root`@`localhost` FUNCTION `f`() RETURNS int(11)\n    DETERMINISTIC\nRETURN 1 ;;",
			"CREATE DEFINER=CURRENT_USER FUNCTION `f`() RETURNS int(11)\n    DETERMINISTIC\nRETURN 1 ;;"},
		// Old mysqldump: routines in executable comments.
		{"/*!50003 CREATE*/ /*!50020 DEFINER=`root`@`localhost`*/ /*!50003 PROCEDURE `p`()\nBEGIN END */;;",
			"/*!50003 CREATE*/ /*!50020 DEFINER=CURRENT_USER*/ /*!50003 PROCEDURE `p`()\nBEGIN END */;;"},
		// Views.
		{"/*!50001 CREATE ALGORITHM=UNDEFINED */\n/*!50013 DEFINER=`root`@`localhost` SQL SECURITY DEFINER */\n/*!50001 VIEW `v` AS select 1 AS `a` */;",
			"/*!50001 CREATE ALGORITHM=UNDEFINED */\n/*!50013 DEFINER=CURRENT_USER SQL SECURITY DEFINER */\n/*!50001 VIEW `v` AS select 1 AS `a` */;"},
		{"CREATE ALGORITHM=UNDEFINED DEFINER=`root`@`localhost` SQL SECURITY DEFINER VIEW `v` AS SELECT 1;",
			"CREATE ALGORITHM=UNDEFINED DEFINER=CURRENT_USER SQL SECURITY DEFINER VIEW `v` AS SELECT 1;"},
		{"CREATE OR REPLACE ALGORITHM = MERGE DEFINER = root@localhost VIEW v AS SELECT 1;",
			"CREATE OR REPLACE ALGORITHM = MERGE DEFINER=CURRENT_USER VIEW v AS SELECT 1;"},
		{"ALTER ALGORITHM=TEMPTABLE DEFINER='admin'@'%' SQL SECURITY INVOKER VIEW v AS SELECT 1;",
			"ALTER ALGORITHM=TEMPTABLE DEFINER=CURRENT_USER SQL SECURITY INVOKER VIEW v AS SELECT 1;"},
		// Triggers.
		{"/*!50003 CREATE*/ /*!50017 DEFINER=`root`@`localhost`*/ /*!50003 TRIGGER `t` BEFORE INSERT ON `x` FOR EACH ROW SET NEW.a = 1 */;;",
			"/*!50003 CREATE*/ /*!50017 DEFINER=CURRENT_USER*/ /*!50003 TRIGGER `t` BEFORE INSERT ON `x` FOR EACH ROW SET NEW.a = 1 */;;"},
		{"CREATE DEFINER=\"root\"@\"localhost\" TRIGGER t BEFORE INSERT ON x FOR EACH ROW SET NEW.a = 1;",
			"CREATE DEFINER=CURRENT_USER TRIGGER t BEFORE INSERT ON x FOR EACH ROW SET NEW.a = 1;"},
		// Events.
		{"/*!50106 CREATE*/ /*!50117 DEFINER=`root`@`localhost`*/ /*!50106 EVENT `e` ON SCHEDULE EVERY 1 DAY DO DELETE FROM t */ ;;",
			"/*!50106 CREATE*/ /*!50117 DEFINER=CURRENT_USER*/ /*!50106 EVENT `e` ON SCHEDULE EVERY 1 DAY DO DELETE FROM t */ ;;"},
		{"ALTER DEFINER=`root`@`localhost` EVENT e ENABLE;", "ALTER DEFINER=CURRENT_USER EVENT e ENABLE;"},
		// MariaDB's own forms.
		{"CREATE OR REPLACE DEFINER=`root`@`localhost` PACKAGE p AS END;", "CREATE OR REPLACE DEFINER=CURRENT_USER PACKAGE p AS END;"},
		{"/*M!100100 CREATE DEFINER=root@localhost PROCEDURE p() SELECT 1 */;", "/*M!100100 CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1 */;"},
		{"CREATE DEFINER=CURRENT_ROLE PROCEDURE p() SELECT 1;", "CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		// Every way to write the account.
		{"create definer=root@localhost procedure p() select 1;", "create DEFINER=CURRENT_USER procedure p() select 1;"},
		{"CREATE DEFINER='root'@'localhost' PROCEDURE p() SELECT 1;", "CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		{"CREATE DEFINER=`root`@`%` PROCEDURE p() SELECT 1;", "CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		{"CREATE DEFINER=root@'%' PROCEDURE p() SELECT 1;", "CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		{"CREATE DEFINER=root@127.0.0.1 PROCEDURE p() SELECT 1;", "CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		{"CREATE DEFINER=`root` PROCEDURE p() SELECT 1;", "CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		{"CREATE DEFINER=some_role PROCEDURE p() SELECT 1;", "CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		{"CREATE DEFINER = `root` @ `localhost` PROCEDURE p() SELECT 1;", "CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		{"CREATE\n  DEFINER\t=\t'it''s'@'h`x' PROCEDURE p() SELECT 1;", "CREATE\n  DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		{"CREATE DEFINER='ro\\'ot'@'localhost' PROCEDURE p() SELECT 1;", "CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		{"CREATE DEFINER=`a``b`@`localhost` PROCEDURE p() SELECT 1;", "CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		{"CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;", "CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		{"CREATE DEFINER=current_user ( ) PROCEDURE p() SELECT 1;", "CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		{"CREATE DEFINER=/* who */root@localhost PROCEDURE p() SELECT 1;", "CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		{"CREATE /* x */ DEFINER=root@localhost PROCEDURE p() SELECT 1;", "CREATE /* x */ DEFINER=CURRENT_USER PROCEDURE p() SELECT 1;"},
		// At the very end of the dump.
		{"CREATE DEFINER=root@localhost", "CREATE DEFINER=CURRENT_USER"},
		{"CREATE DEFINER=`root`@`localhost`", "CREATE DEFINER=CURRENT_USER"},
		{"CREATE DEFINER=root", "CREATE DEFINER=CURRENT_USER"},
	} {
		got, n := rewriteDefiners(t, tc.in)
		if got != tc.want || n != 1 {
			t.Errorf("%q:\ngot  %q (%d rewritten)\nwant %q", tc.in, got, n, tc.want)
		}
	}
}

func TestDefinerTextUntouched(t *testing.T) {
	for _, in := range []string{
		// Strings, quoted names and comments.
		"INSERT INTO `t` VALUES ('CREATE DEFINER=`root`@`localhost` PROCEDURE p()');",
		"INSERT INTO `t` VALUES (\"CREATE DEFINER=root@localhost PROCEDURE\");",
		"INSERT INTO `t` VALUES ('it\\'s CREATE DEFINER=root@localhost', 'a''b CREATE DEFINER=x');",
		"INSERT INTO `t` VALUES ('\\\\', 'CREATE DEFINER=root@localhost');",
		"CREATE TABLE `a``CREATE DEFINER=root@localhost` (i INT);",
		"-- CREATE DEFINER=root@localhost PROCEDURE p()\n",
		"# CREATE DEFINER=root@localhost PROCEDURE p()\n",
		"/* CREATE DEFINER=root@localhost PROCEDURE p() */",
		"/*+ CREATE DEFINER=root@localhost */ SELECT 1;",
		"/*!50001 CREATE VIEW `v` AS SELECT '*/ CREATE DEFINER=root@localhost' AS `a` */;",
		"SELECT 1 -- CREATE DEFINER=root@localhost\n;",
		// DEFINER where it is not a DEFINER clause.
		"UPDATE `t` SET definer = 'root@localhost' WHERE definer = 'x';",
		"SELECT * FROM information_schema.ROUTINES WHERE DEFINER = 'root@localhost';",
		"CREATE TABLE definer (definer VARCHAR(10));",
		"INSERT INTO t (definer) VALUES ('a') ON DUPLICATE KEY UPDATE definer = VALUES(definer);",
		"CREATE TABLE t (a INT) ENGINE=MERGE UNION=(x) DEFINER=1;",
		"ALTER TABLE t ALGORITHM=INPLACE, ADD COLUMN definer INT;",
		"/*!50003 CREATE*/ /*!50003 TRIGGER t BEFORE INSERT ON x FOR EACH ROW SET NEW.definer = 1 */;;",
		"SELECT 1 OR REPLACE('a','b','c');",
		// Hex blobs and long words pass through.
		"INSERT INTO t VALUES (0x" + strings.Repeat("4142", 5000) + ");",
		// Not a complete clause: left for the server to refuse.
		"CREATE DEFINER PROCEDURE p() SELECT 1;",
		"CREATE DEFINER=@localhost PROCEDURE p() SELECT 1;",
		"CREATE DEFINER=root@ PROCEDURE p() SELECT 1;",
		"CREATE DEFINER=CURRENT_USER( PROCEDURE p() SELECT 1;",
		"CREATE DEFINER='" + strings.Repeat("a", maxClause) + "'@'localhost' PROCEDURE p() SELECT 1;",
		// Bytes the lexer holds for a moment at the end.
		"SELECT 1 -", "SELECT 1 --", "SELECT 1 /", "SELECT 1 /*", "SELECT 1 /*M", "SELECT 'a'", "SELECT `a`",
		"/*!50001 SELECT 2 *", "SELECT 1 /*!", "SELECT 1 /*M!1001",
		"", "\x00\xff\r\n",
	} {
		got, n := rewriteDefiners(t, in)
		if got != in || n != 0 {
			t.Errorf("changed (%d):\n%q\n%q", n, in, got)
		}
	}
}

// A dump with DELIMITER changes and CRLF line ends, and DEFINER text in its
// data.
func TestDefinerDump(t *testing.T) {
	dump := `/*M!999999\- enable the sandbox mode */
-- MariaDB dump 10.19-11.4.5-MariaDB, for debian-linux-gnu (x86_64)
/*!40101 SET @OLD_CHARACTER_SET_CLIENT=@@CHARACTER_SET_CLIENT */;
DROP TABLE IF EXISTS ` + "`notes`" + `;
CREATE TABLE ` + "`notes`" + ` (
  ` + "`id`" + ` int(11) NOT NULL,
  ` + "`txt`" + ` text DEFAULT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
INSERT INTO ` + "`notes`" + ` VALUES (1,'CREATE DEFINER=` + "`root`@`localhost`" + ` PROCEDURE x()'),(2,'DEFINER=root@localhost'),(3,'a;;b');
/*!50003 SET @saved_sql_mode       = @@sql_mode */ ;
DELIMITER ;;
/*!50003 CREATE*/ /*!50017 DEFINER=` + "`root`@`localhost`" + `*/ /*!50003 TRIGGER ` + "`notes_bi`" + ` BEFORE INSERT ON ` + "`notes`" + ` FOR EACH ROW BEGIN
  SET NEW.txt = CONCAT('DEFINER=', NEW.txt);
END */;;
DELIMITER ;
DELIMITER ;;
CREATE DEFINER=` + "`root`@`localhost`" + ` PROCEDURE ` + "`p`" + `()
BEGIN
  -- CREATE DEFINER=root@localhost in a comment
  SELECT 'DEFINER=` + "`root`@`localhost`" + `' AS a;
END ;;
/*!50106 CREATE*/ /*!50117 DEFINER=` + "`root`@`localhost`" + `*/ /*!50106 EVENT ` + "`e`" + ` ON SCHEDULE EVERY 1 DAY STARTS '2026-01-01 00:00:00' ON COMPLETION NOT PRESERVE ENABLE DO DELETE FROM notes WHERE id = 0 */ ;;
DELIMITER ;
/*!50001 DROP VIEW IF EXISTS ` + "`v`" + `*/;
/*!50001 CREATE ALGORITHM=UNDEFINED */
/*!50013 DEFINER=` + "`root`@`localhost`" + ` SQL SECURITY DEFINER */
/*!50001 VIEW ` + "`v`" + ` AS select ` + "`notes`.`id`" + ` AS ` + "`id`" + ` from ` + "`notes`" + ` */;
`
	want := strings.ReplaceAll(dump, "DEFINER=`root`@`localhost`*/ /*!50003 TRIGGER", "DEFINER=CURRENT_USER*/ /*!50003 TRIGGER")
	want = strings.ReplaceAll(want, "CREATE DEFINER=`root`@`localhost` PROCEDURE `p`", "CREATE DEFINER=CURRENT_USER PROCEDURE `p`")
	want = strings.ReplaceAll(want, "DEFINER=`root`@`localhost`*/ /*!50106 EVENT", "DEFINER=CURRENT_USER*/ /*!50106 EVENT")
	want = strings.ReplaceAll(want, "/*!50013 DEFINER=`root`@`localhost` SQL", "/*!50013 DEFINER=CURRENT_USER SQL")
	for _, eol := range []string{"\n", "\r\n"} {
		in := strings.ReplaceAll(dump, "\n", eol)
		got, n := rewriteDefiners(t, in)
		if w := strings.ReplaceAll(want, "\n", eol); got != w || n != 4 {
			t.Errorf("line end %q: %d rewritten:\n%s", eol, n, got)
		}
	}
}

// loopReader repeats a block up to n bytes.
type loopReader struct {
	block []byte
	off   int
	left  int64
}

func (l *loopReader) Read(p []byte) (int, error) {
	if l.left <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > l.left {
		p = p[:l.left]
	}
	n := 0
	for n < len(p) {
		c := copy(p[n:], l.block[l.off:])
		n += c
		l.off = (l.off + c) % len(l.block)
	}
	l.left -= int64(n)
	return n, nil
}

// memWriter counts what it gets and samples the heap now and then.
type memWriter struct {
	n, next int64
	maxHeap uint64
}

func (w *memWriter) Write(p []byte) (int, error) {
	w.n += int64(len(p))
	if w.n >= w.next {
		w.next += 64 << 20
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		w.maxHeap = max(w.maxHeap, ms.HeapAlloc)
	}
	return len(p), nil
}

// A dump of 1 GB streams through in constant memory.
func TestDefinerLargeDump(t *testing.T) {
	size := int64(1 << 30)
	if testing.Short() {
		size = 64 << 20
	}
	var block bytes.Buffer
	block.WriteString("INSERT INTO `t` VALUES ")
	for i := 0; block.Len() < 60<<10; i++ {
		block.WriteString("(1,'some text with \\'quotes\\' and DEFINER=root@localhost',0x4142434445,NULL),")
	}
	block.WriteString("(2,'');\nDELIMITER ;;\n/*!50003 CREATE*/ /*!50017 DEFINER=`root`@`localhost`*/ /*!50003 TRIGGER t BEFORE INSERT ON x FOR EACH ROW SET NEW.a = 1 */;;\nDELIMITER ;\n")
	blocks := size / int64(block.Len())
	size = blocks * int64(block.Len())

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	w := &memWriter{}
	f := newDefinerRewriter(&loopReader{block: block.Bytes(), left: size})
	start := time.Now()
	n, err := io.Copy(w, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d MB in %v", size>>20, time.Since(start))
	grow := len("DEFINER=CURRENT_USER") - len("DEFINER=`root`@`localhost`")
	if n != size+blocks*int64(grow) || f.rewritten.Load() != blocks {
		t.Fatalf("copied %d bytes with %d definers rewritten, want %d and %d", n, f.rewritten.Load(), size+blocks*int64(grow), blocks)
	}
	if w.maxHeap > before.HeapAlloc+8<<20 {
		t.Errorf("heap grew from %d to %d bytes", before.HeapAlloc, w.maxHeap)
	}
}
