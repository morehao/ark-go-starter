package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/morehao/golib/gutil"
)

// TestIAMConfig_EffectiveMode 覆盖两态 mode 的归一化与非法值处理。
func TestIAMConfig_EffectiveMode(t *testing.T) {
	cases := []struct {
		name string
		cfg  IAMConfig
		want string
	}{
		{"默认零值 → disabled", IAMConfig{}, ModeDisabled},
		{"显式 mode:disabled", IAMConfig{Mode: ModeDisabled}, ModeDisabled},
		{"mode:rp", IAMConfig{Mode: ModeRP}, ModeRP},
		{"空白与大写归一 \"  RP \"", IAMConfig{Mode: "  RP "}, ModeRP},
		{"非法 mode 原样返回（交由 Validate 报错）", IAMConfig{Mode: "Bogus"}, "bogus"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.cfg.EffectiveMode())
		})
	}
}

// TestIAMConfig_Validate 覆盖合法/非法 mode 的校验结果。
func TestIAMConfig_Validate(t *testing.T) {
	t.Run("默认 disabled 合法", func(t *testing.T) {
		assert.NoError(t, IAMConfig{}.Validate())
	})
	t.Run("rp 合法", func(t *testing.T) {
		assert.NoError(t, IAMConfig{Mode: ModeRP}.Validate())
	})
	t.Run("op 被拒绝", func(t *testing.T) {
		require.Error(t, IAMConfig{Mode: "op"}.Validate())
	})
	t.Run("非法 mode 报错", func(t *testing.T) {
		err := IAMConfig{Mode: "bogus"}.Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid iam.mode")
	})
}

// TestShippedConfigsDBConfigsHaveDSN 守护 golib v1.41.2 的破坏性改名（dbgorm.Config.URL → DSN）。
//
// 键名写成旧的 url 不会报「未知字段」，只会让 Config.DSN 静默为空，直到连库才炸
// "no registered dialector matches dsn"。随仓库发布的每份配置都必须能读出非空 dsn。
func TestShippedConfigsDBConfigsHaveDSN(t *testing.T) {
	for _, name := range []string{"config.yaml", "config.test.yaml", "config.prod.yaml"} {
		t.Run(name, func(t *testing.T) {
			var cfg Config
			gutil.LoadYamlConfig(name, &cfg)

			require.NotEmpty(t, cfg.DBConfigs, "db_configs 不能为空")
			for i, dbCfg := range cfg.DBConfigs {
				assert.NotEmpty(t, dbCfg.DSN, "db_configs[%d].dsn 为空：配置可能仍用已废弃的 url 键", i)
				assert.Contains(t, dbCfg.DSN, "://", "db_configs[%d].dsn 应仍是带 scheme 的连接串", i)
			}
		})
	}
}
