import { describe, it, expect } from 'vitest'
import { codeOf, messageOf } from './apiMessage'

describe('messageOf', () => {
  it('should return the error text of a JSON body when the message has a status prefix', () => {
    expect(messageOf(new Error('400 {"error":"wait_seconds is required"}\n'))).toBe('wait_seconds is required')
  })

  it('should return the text as it is when the body is not JSON', () => {
    expect(messageOf(new Error('502 bad gateway'))).toBe('502 bad gateway')
    expect(messageOf(new Error('400 {not json}'))).toBe('400 {not json}')
  })

  it('should return the text when the JSON body has no error string', () => {
    expect(messageOf(new Error('400 {"error":5}'))).toBe('400 {"error":5}')
  })

  it('should stringify a value that is not an Error', () => {
    expect(messageOf('boom')).toBe('boom')
  })
})

describe('codeOf', () => {
  it('should return the code of a JSON body when the message has a status prefix', () => {
    expect(codeOf(new Error('409 {"code":"outside","error":"x"}'))).toBe('outside')
  })

  it('should return an empty string when the body has no code or is not JSON', () => {
    expect(codeOf(new Error('500 oops'))).toBe('')
    expect(codeOf(new Error('409 {"error":"x"}'))).toBe('')
    expect(codeOf(new Error('409 {"code":5}'))).toBe('')
  })

  it('should return an empty string when the value is not an Error', () => {
    expect(codeOf('x')).toBe('')
  })
})
