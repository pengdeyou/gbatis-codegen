// Command gbatis-codegen 从数据库表结构生成 Go 实体代码。
//
// 用法：
//
//	gbatis-codegen -driver mysql -dsn "user:pass@tcp(127.0.0.1:3306)/db" \
//	    -package model -out ./internal/model
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gitee.com/gbatis/gbatis-codegen/v2/codegen"
	"gitee.com/gbatis/gbatis/v2"

	// 注册数据库驱动（按需增减）
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"
	_ "modernc.org/sqlite"
)

func main() {
	var (
		driver   = flag.String("driver", "mysql", "数据库驱动名（mysql/postgres/sqlite/...）")
		dsn      = flag.String("dsn", "", "数据源字符串")
		pkg      = flag.String("package", "model", "生成文件的包名")
		outDir   = flag.String("out", "./model", "输出目录")
		prefix   = flag.String("prefix", "", "结构体名前缀")
		suffix   = flag.String("suffix", "", "结构体名后缀")
		tagName  = flag.String("tag", "gbatis", "结构体标签名")
		include  = flag.String("include", "", "只生成这些表（逗号分隔）")
		exclude  = flag.String("exclude", "", "排除这些表（逗号分隔）")
		tmpls    = flag.String("templates", "entity", "要生成的模板：entity,service,controller（逗号分隔）")
		svcPkg   = flag.String("service-package", "service", "服务层包名")
		ctrlPkg  = flag.String("controller-package", "controller", "控制器包名")
		routePfx = flag.String("route-prefix", "", "控制器路由前缀（默认取表名复数）")
		impPath  = flag.String("import-path", "", "生成代码的导入路径前缀（如 myapp/internal），控制器据此引用服务层")
	)
	flag.Parse()

	if *dsn == "" {
		fmt.Fprintln(os.Stderr, "错误：必须提供 -dsn")
		flag.Usage()
		os.Exit(1)
	}

	dl, err := codegen.DialectFor(*driver)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误：%v\n", err)
		os.Exit(1)
	}

	engine, err := gbatis.Open(*driver, *dsn, gbatis.WithDialect(dl))
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误：打开数据库失败：%v\n", err)
		os.Exit(1)
	}
	defer engine.Close()

	templates, err := codegen.ParseTemplateKinds(*tmpls)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误：%v\n", err)
		os.Exit(1)
	}

	cfg := codegen.Config{
		Package:           *pkg,
		StructPrefix:      *prefix,
		StructSuffix:      *suffix,
		OutputDir:         *outDir,
		TagName:           *tagName,
		IncludeTables:     splitList(*include),
		ExcludeTables:     splitList(*exclude),
		Templates:         templates,
		ServicePackage:    *svcPkg,
		ControllerPackage: *ctrlPkg,
		RoutePrefix:       *routePfx,
		ImportPath:        *impPath,
	}

	gen := codegen.NewGenerator(engine, cfg)
	files, err := gen.Generate(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误：生成失败：%v\n", err)
		os.Exit(1)
	}

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "错误：创建输出目录失败：%v\n", err)
		os.Exit(1)
	}

	for name, content := range files {
		path := filepath.Join(*outDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "错误：创建目录失败：%v\n", err)
			os.Exit(1)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "错误：写入 %s 失败：%v\n", path, err)
			os.Exit(1)
		}
		fmt.Printf("生成 %s\n", path)
	}
	fmt.Printf("共生成 %d 个文件\n", len(files))
}

// splitList 把逗号分隔的字符串拆成切片。
func splitList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
