import { afterEach, beforeEach, vi } from 'vitest'

import type { DocumentView } from '@/api/types'
import { chunkFixture, documentListFixture, envelope, jsonResponse } from '@/test/fixtures'

export function mockKnowledgeFetch() {
  const fetchMock = vi.fn()
  beforeEach(() => {
    vi.stubGlobal('fetch', fetchMock)
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    fetchMock.mockReset()
  })

  function mockDocument(doc: DocumentView, content: string) {
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/v1/documents?limit=20&offset=0') {
        return jsonOk(envelope(documentListFixture([doc])))
      }
      if (url === `/api/v1/documents/${doc.id}`) {
        return jsonOk(envelope(doc))
      }
      if (url === `/api/v1/documents/${doc.id}/chunks?limit=100&offset=0`) {
        return jsonOk(envelope(chunkList([chunkFixture({ content })])))
      }
      return jsonOk({ code: 'NOT_FOUND', message: 'unexpected url: ' + url }, 404)
    })
  }

  return { fetchMock, mockDocument }
}

export function jsonOk(body: unknown, status = 200) {
  return Promise.resolve(jsonResponse(body, status))
}

export function chunkList(chunks: ReturnType<typeof chunkFixture>[]) {
  return { items: chunks, total: chunks.length, limit: 100, offset: 0 }
}
