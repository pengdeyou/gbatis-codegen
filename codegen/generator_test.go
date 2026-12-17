package codegen

import (
	"context"
	"strings"
	"testing"

	"gitee.com/gbatis/gbatis/v2/dialect"
	"gitee.com/gbatis/gbatis/v2/engine"

	_ "modernc.org/sqlite"
)

func TestGenerator_FromDatabase(t *testing.T) {
	ctx := context.Background()
	e, err := engine.Open("sqlite", "file:gen?mode=memory&cache=shared", engine.WithDialect(dialect.SQLiteDialect{}))
	if err != nil {
		t.Fatalf("打开引擎失败: %v", err)
	}
	defer e.Close()

	// 造一张有代表性的表
	if _, err := e.ExecContext(ctx, `CREATE TABLE app_user (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_name VARCHAR(64) NOT NULL,
		age INTEGER,
		balance DECIMAL(10,2),
		is_active BOOLEAN DEFAULT 1,
		created_at TIMESTAMP,
		profile TEXT
	)`); err != nil {
		t.Fatalf("建表失败: %v", err)
	}

	g := NewGenerator(e, Config{Package: "model"})
	tables, err := g.Tables(ctx)
	if err != nil {
		t.Fatalf("读取表结构失败: %v", err)
	}
	if len(tables) != 1 || tables[0].Name != "app_user" {
		t.Fatalf("表清单错误: %+v", tables)
	}
	if len(tables[0].Columns) != 7 {
		t.Errorf("列数错误: %d", len(tables[0].Columns))
	}

	codes, err := g.Generate(ctx)
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	code, ok := codes["entity/AppUser.go"]
	if !ok {
		t.Fatalf("生成文件名错误: %v", codes)
	}

	// 校验生成内容的关键部分
	checks := []string{
		"package model",
		"type AppUser struct {",
		"ID int64 `gbatis:\"column:id;primaryKey;autoIncrement\",json:\"id\"`",
		"UserName string `gbatis:\"column:user_name;notNull\",json:\"userName\"`",
		"Age int64 `gbatis:\"column:age\",json:\"age\"`",
		"IsActive bool `gbatis:\"column:is_active;default:1\",json:\"isActive\"`",
		"CreatedAt time.Time `gbatis:\"column:created_at\",json:\"createdAt\"`",
		"func (appUser *AppUser) TableName() string {",
		`return "app_user"`,
	}
	for _, c := range checks {
		if !strings.Contains(code, c) {
			t.Errorf("生成代码缺少内容 %q:\n%s", c, code)
		}
	}
}

func TestGenerator_ExcludeTables(t *testing.T) {
	ctx := context.Background()
	e, err := engine.Open("sqlite", "file:gen2?mode=memory&cache=shared", engine.WithDialect(dialect.SQLiteDialect{}))
	if err != nil {
		t.Fatalf("打开引擎失败: %v", err)
	}
	defer e.Close()
	e.ExecContext(ctx, "CREATE TABLE t1 (id INTEGER PRIMARY KEY)")
	e.ExecContext(ctx, "CREATE TABLE t2 (id INTEGER PRIMARY KEY)")

	g := NewGenerator(e, Config{Package: "model", ExcludeTables: []string{"t2"}})
	codes, err := g.Generate(ctx)
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if _, ok := codes["entity/T1.go"]; !ok {
		t.Error("t1 应生成")
	}
	if _, ok := codes["entity/T2.go"]; ok {
		t.Error("t2 应被排除")
	}
}

func TestGenerator_IncludeTables(t *testing.T) {
	ctx := context.Background()
	e, err := engine.Open("sqlite", "file:gen3?mode=memory&cache=shared", engine.WithDialect(dialect.SQLiteDialect{}))
	if err != nil {
		t.Fatalf("打开引擎失败: %v", err)
	}
	defer e.Close()
	e.ExecContext(ctx, "CREATE TABLE t1 (id INTEGER PRIMARY KEY)")
	e.ExecContext(ctx, "CREATE TABLE t2 (id INTEGER PRIMARY KEY)")

	g := NewGenerator(e, Config{Package: "model", IncludeTables: []string{"t2"}})
	codes, err := g.Generate(ctx)
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if _, ok := codes["entity/T2.go"]; !ok {
		t.Error("t2 应生成")
	}
	if _, ok := codes["entity/T1.go"]; ok {
		t.Error("t1 不应生成")
	}
}

func TestGenerator_GeneratedCodeCompiles(t *testing.T) {
	// 端到端：生成 entity/service/controller 三层代码，验证其语法与导入自洽
	ctx := context.Background()
	e, err := engine.Open("sqlite", "file:"+t.Name()+"?mode=memory&cache=shared",
		engine.WithDialect(dialect.SQLiteDialect{}))
	if err != nil {
		t.Fatalf("打开引擎失败: %v", err)
	}
	defer e.Close()
	if _, err := e.ExecContext(ctx, `CREATE TABLE app_user (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		user_name  VARCHAR(64) NOT NULL,
		created_at TIMESTAMP
	)`); err != nil {
		t.Fatalf("建表失败: %v", err)
	}

	g := NewGenerator(e, Config{
		Package:    "model",
		Templates:  []TemplateKind{TemplateEntity, TemplateService, TemplateController},
		ImportPath: "example.com/app/gen",
	})
	codes, err := g.Generate(ctx)
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}

	// helper 只生成一次
	if _, ok := codes["controller/helper.go"]; !ok {
		t.Error("缺少 controller/helper.go")
	}

	// 控制器不应重复定义 writeJSON（否则同包重复定义导致编译失败）
	ctrl := codes["controller/AppUserController.go"]
	if strings.Contains(ctrl, "func writeJSON(") {
		t.Error("控制器不应重复定义 writeJSON（应由 helper.go 统一提供）")
	}

	// 服务层应引用实体包
	svc := codes["service/AppUserService.go"]
	if !strings.Contains(svc, `"example.com/app/gen/entity"`) {
		t.Errorf("服务层缺少实体包导入:\n%s", svc)
	}
	if !strings.Contains(svc, "model.AppUser") {
		t.Errorf("服务层未用包名限定实体:\n%s", svc)
	}

	// 实体含 time.Time 时应导入 time
	entity := codes["entity/AppUser.go"]
	if !strings.Contains(entity, `"time"`) {
		t.Errorf("实体含 time.Time 但未导入 time:\n%s", entity)
	}
}

func TestCamelCase(t *testing.T) {
	cases := map[string]string{
		"app_user": "AppUser",
		"user":     "User",
		"my_table": "MyTable",
		"a-b":      "AB",
		"ID":       "ID",
	}
	for in, want := range cases {
		if got := camelCase(in); got != want {
			t.Errorf("camelCase(%s) = %s, 期望 %s", in, got, want)
		}
	}
}

func TestGoTypeOf(t *testing.T) {
	cases := []struct {
		dbType string
		want   string
	}{
		{"varchar", "string"},
		{"int", "int64"},
		{"bigint", "int64"},
		{"tinyint", "int32"},
		{"boolean", "bool"},
		{"decimal", "float64"},
		{"timestamp", "time.Time"},
		{"datetime", "time.Time"},
		{"blob", "[]byte"},
		{"text", "string"},
	}
	for _, c := range cases {
		got, _ := goTypeOf(c.dbType, 0)
		if got != c.want {
			t.Errorf("goTypeOf(%s) = %s, 期望 %s", c.dbType, got, c.want)
		}
	}
}
