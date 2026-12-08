import { useMutation } from '@tanstack/react-query'

import { ApiError } from '@/api/errors'

type AuthorizationStart = { authorization_url: string }

export function useAuthorization<Input>(request: (input: Input) => Promise<AuthorizationStart>) {
  const mutation = useMutation({
    gcTime: 0,
    mutationFn: async (input: Input) => {
      const result = await request(input)
      try {
        const url = new URL(result.authorization_url)
        if ((url.protocol === 'https:' || url.protocol === 'http:') && !url.username && !url.password) {
          return result.authorization_url
        }
      } catch {
        // Invalid or missing URL is handled below.
      }
      throw new ApiError('无法打开授权页面', { kind: 'malformed' })
    },
  })

  return {
    ...mutation,
    start: (input: Input) => mutation.mutate(input, { onSuccess: (url) => globalThis.location.assign(url) }),
  }
}
