import globals from "globals";
import reactHooks from "eslint-plugin-react-hooks";
import tseslint from "typescript-eslint";

// 轻量化架构边界与 React Hooks 门禁：
// 1. 禁止 feature/<域>/<座> 横向跨座互引（同座内部用 ./ 相对路径，公共能力统一经 shared/ 引用）；
// 2. 禁止 feature/ 与页面层直接裸调全局 fetch（统一走 shared/api 鉴权与 401 单飞续签内核）；
// 3. 强制 React Hooks 调用规则检查。
export default tseslint.config(
  {
    ignores: ["dist/**", "node_modules/**", "scripts/**"],
  },
  {
    files: ["src/**/*.{ts,tsx}"],
    languageOptions: {
      parser: tseslint.parser,
      parserOptions: {
        ecmaVersion: "latest",
        sourceType: "module",
        ecmaFeatures: { jsx: true },
      },
      globals: {
        ...globals.browser,
        ...globals.es2022,
      },
    },
    plugins: {
      "@typescript-eslint": tseslint.plugin,
      "react-hooks": reactHooks,
    },
    rules: {
      "react-hooks/rules-of-hooks": "error",
      "react-hooks/exhaustive-deps": "warn",
      "@typescript-eslint/no-unused-vars": [
        "warn",
        { argsIgnorePattern: "^_", varsIgnorePattern: "^_" },
      ],
    },
  },
  {
    files: ["src/feature/**/*.{ts,tsx}"],
    ignores: ["src/feature/**/*.test.{ts,tsx}"],
    rules: {
      "no-restricted-globals": [
        "error",
        {
          name: "fetch",
          message: "禁止在 feature 层直接调用全局 fetch，请统一经 shared/api 发起请求。",
        },
      ],
      "no-restricted-imports": [
        "error",
        {
          patterns: [
            {
              regex: "^\\.\\./(?!\\.\\./\\.\\./shared/)(?!\\.\\./\\.\\./\\.\\./shared/).*",
              message: "禁止跨 feature/<域>/<座> 横向互引；同座内请使用 ./ 相对导入，公共能力请统一经 shared/ 引入。",
            },
          ],
        },
      ],
    },
  },
);
