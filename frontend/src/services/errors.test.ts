import { describe, expect, it } from 'vitest'
import { errorMessage, toAppError } from './errors'

const RUNNING_MESSAGE = '实例正在运行，退出游戏后才能修改内容。'

describe('统一前端错误转换', () => {
  it.each([
    ['Error', new Error(RUNNING_MESSAGE)],
    ['Wails RuntimeError + 结构化 cause', Object.assign(new Error('binding failed'), {
      cause: { code: 'APP_STATE_001', message: RUNNING_MESSAGE, retryable: false },
    })],
    ['结构化对象 message', { code: 'APP_STATE_001', message: RUNNING_MESSAGE }],
    ['结构化对象 error', { code: 'APP_STATE_001', error: RUNNING_MESSAGE }],
    ['嵌套 error.message', { error: { message: RUNNING_MESSAGE } }],
    ['嵌套 details.reason', { details: { reason: RUNNING_MESSAGE } }],
    ['details.message', { details: { message: RUNNING_MESSAGE } }],
    ['结构化对象 cause.message', { cause: { code: 'APP_STATE_001', message: RUNNING_MESSAGE } }],
    ['Error.cause.cause 嵌套', new Error('outer', { cause: new Error('middle', { cause: { message: RUNNING_MESSAGE } }) })],
    ['details 是 JSON 字符串', { details: JSON.stringify({ message: RUNNING_MESSAGE }) }],
    ['error 对象嵌套 message', { error: { code: 'APP_STATE_001', message: RUNNING_MESSAGE } }],
    ['message 是嵌套对象', { message: { code: 'APP_STATE_001', message: RUNNING_MESSAGE } }],
    ['JSON 字符串', JSON.stringify({ code: 'APP_STATE_001', message: RUNNING_MESSAGE })],
    ['message 内嵌 JSON 字符串', JSON.stringify({ code: 'APP_STATE_001', message: JSON.stringify({ code: 'APP_STATE_001', message: RUNNING_MESSAGE }) })],
    ['纯字符串', RUNNING_MESSAGE],
    ['错误码前缀文本', `APP_STATE_001: ${RUNNING_MESSAGE}`],
  ])('%s → 提取可读文案', (_name, input) => {
    const normalized = toAppError(input)
    expect(normalized.message).toBe(RUNNING_MESSAGE)
    expect(normalized.message).not.toContain('[object Object]')
    expect(normalized.message).not.toContain('undefined')
  })

  it('无法识别或空 message 时回退为可读兜底而不是 [object Object]', () => {
    for (const input of [null, undefined, {}, { message: '' }, { message: {} }, 123, []]) {
      const message = errorMessage(input)
      expect(message).toBe('操作失败，请稍后重试。')
      expect(message).not.toContain('[object Object]')
      expect(message).not.toContain('undefined')
    }
  })

  it('processor 长失败文案保留坐标/退出码/timeout/stderr 核心信息，不被 200 字截断', () => {
    const message = 'processor #1/6 net.minecraftforge:installertools:1.4.1 失败：exit code 1，timeout=false，耗时 1.42s，Java 17；缺少输入文件（FileNotFoundException/NoSuchFileException）；stderr: java.io.FileNotFoundException: C:\\data\\libraries\\missing.zip (The system cannot find the file specified)'
    const normalized = toAppError(`LOADER_INSTALLER_001: ${message}`)
    for (const part of ['net.minecraftforge:installertools:1.4.1', 'exit code 1', 'timeout=false', 'FileNotFoundException', '缺少输入文件']) {
      expect(normalized.message).toContain(part)
    }
    expect(normalized.message.length).toBeGreaterThan(200)
    expect(normalized.message).not.toContain('[object Object]')
    expect(normalized.message).not.toContain('undefined')
  })
})
