package codegen

import (
	"context"
	"strings"
	"testing"

	"gitee.com/gbatis/gbatis/v2/dialect"
	"gitee.com/gbatis/gbatis/v2/engine"

	_ "modernc.org/sqlite"
)

// setupDB 建一张测试表。
func setupDB(t *testing.T) *engine.Engine {
	t.Helper()
	e, err := engine.Open("sqlite", "file:"+t.Name()+"?mode=memory&cache=shared",
		engine.WithDialect(dialect.SQLiteDialect{}))
	if err != nil {
		t.Fatalf("打开引擎失败: %v", err)
	}
	t.Cleanup(func() { _ = e.Close() })
	if _, err := e.ExecContext(context.Background(), `CREATE TABLE app_user (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		user_name   VARCHAR(64) NOT NULL,
		age         INTEGER,
		created_at  TIMESTAMP
	)`); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	return e
}

func TestTemplate_MultiKinds(t *testing.T) {
	ctx := context.Background()
	e := setupDB(t)

	g := NewGenerator(e, Config{
		Package:   "model",
		Templates: []TemplateKind{TemplateEntity, TemplateService, TemplateController},
	})
	codes, err := g.Generate(ctx)
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}

	// 三个模板各一个文件（外加一次 helper.go），且按类型分目录
	if len(codes) != 4 {
		t.Fatalf("应生成 4 个文件，实际 %d: %v", len(codes), codes)
	}
	if _, ok := codes["controller/helper.go"]; !ok {
		t.Error("缺少 controller/helper.go")
	}
	entity, ok := codes["entity/AppUser.go"]
	if !ok {
		t.Fatalf("缺少实体文件: %v", codes)
	}
	svc, ok := codes["service/AppUserService.go"]
	if !ok {
		t.Fatalf("缺少服务文件: %v", codes)
	}
	ctrl, ok := codes["controller/AppUserController.go"]
	if !ok {
		t.Fatalf("缺少控制器文件: %v", codes)
	}

	// 实体含 gbatis tag
	if !strings.Contains(entity, `gbatis:"column:id;primaryKey;autoIncrement"`) {
		t.Errorf("实体缺少主键标签:\n%s", entity)
	}
	// 服务层内嵌 gbatis.Service（实体以包名限定）
	if !strings.Contains(svc, "*gbatis.Service[model.AppUser]") {
		t.Errorf("服务层未内嵌 gbatis.Service:\n%s", svc)
	}
	if !strings.Contains(svc, "func NewAppUserService(engine *gbatis.Engine)") {
		t.Errorf("服务层缺少构造函数:\n%s", svc)
	}
	// 控制器用 net/http
	if !strings.Contains(ctrl, "net/http") || !strings.Contains(ctrl, "RegisterRoutes") {
		t.Errorf("控制器内容异常:\n%s", ctrl)
	}
}

func TestTemplate_EntityOnly(t *testing.T) {
	ctx := context.Background()
	e := setupDB(t)

	g := NewGenerator(e, Config{Package: "model"})
	codes, err := g.Generate(ctx)
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(codes) != 1 {
		t.Fatalf("默认只生成实体，实际 %d 个: %v", len(codes), codes)
	}
	if _, ok := codes["entity/AppUser.go"]; !ok {
		t.Errorf("实体文件路径错误: %v", codes)
	}
}

func TestTemplate_ParseTemplateKinds(t *testing.T) {
	kinds, err := ParseTemplateKinds("entity,service")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(kinds) != 2 || kinds[0] != TemplateEntity || kinds[1] != TemplateService {
		t.Errorf("解析结果错误: %v", kinds)
	}
	// 空串默认只有实体
	kinds, _ = ParseTemplateKinds("")
	if len(kinds) != 1 || kinds[0] != TemplateEntity {
		t.Errorf("默认值错误: %v", kinds)
	}
	// 非法类型报错
	if _, err := ParseTemplateKinds("unknown"); err == nil {
		t.Error("非法模板类型应报错")
	}
}

func TestTemplate_RenderTemplate(t *testing.T) {
	data := TemplateData{
		StructName:       "User",
		StructVar:        "user",
		TableName:        "users",
		Package:          "model",
		ServicePackage:   "service",
		TagName:          "gbatis",
		PrimaryFieldGo:   "ID",
		PrimaryFieldVar:  "id",
		PrimaryFieldType: "uint",
		Fields: []FieldInfo{
			{Name: "ID", Column: "id", Type: "uint", JSONTag: "id", Tag: "column:id;primaryKey"},
		},
	}
	out, err := RenderTemplate(TemplateEntity, data)
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	if !strings.Contains(out, "type User struct") {
		t.Errorf("实体内容错误:\n%s", out)
	}

	out, err = RenderTemplate(TemplateService, data)
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	if !strings.Contains(out, "UserService") || !strings.Contains(out, "FindByID") {
		t.Errorf("服务内容错误:\n%s", out)
	}

	// 未知模板类型报错
	if _, err := RenderTemplate("unknown", data); err == nil {
		t.Error("未知模板应报错")
	}
}

func TestLowerFirst_Abbreviation(t *testing.T) {
	cases := map[string]string{
		"ID":       "id",
		"URL":      "url",
		"UserName": "userName",
		"Name":     "name",
	}
	for in, want := range cases {
		if got := lowerFirst(in); got != want {
			t.Errorf("lowerFirst(%s) = %s, 期望 %s", in, got, want)
		}
	}
}
