import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

/** 前端单元测试配置：jsdom 环境，只运行 src 下的 *.test.ts(x)。 */
export default defineConfig({
  plugins: [react()],
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.{ts,tsx}'],
    setupFiles: ['./vitest.setup.ts'],
    restoreMocks: true,
  },
})
