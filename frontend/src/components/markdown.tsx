import ReactMarkdown, { type Components } from 'react-markdown'
import { Link } from 'react-router'
import remarkGfm from 'remark-gfm'

const components: Components = {
  p: ({ children }) => <p className="mb-3 leading-relaxed text-primary last:mb-0">{children}</p>,
  h1: ({ children }) => <h1 className="mt-5 mb-2 text-lg font-semibold text-primary first:mt-0">{children}</h1>,
  h2: ({ children }) => <h2 className="mt-4 mb-2 text-base font-semibold text-primary first:mt-0">{children}</h2>,
  h3: ({ children }) => <h3 className="mt-3 mb-1.5 text-sm font-semibold text-primary first:mt-0">{children}</h3>,
  ul: ({ children }) => <ul className="mb-3 list-disc space-y-1 pl-5 text-primary">{children}</ul>,
  ol: ({ children }) => <ol className="mb-3 list-decimal space-y-1 pl-5 text-primary">{children}</ol>,
  li: ({ children }) => <li className="pl-0.5">{children}</li>,
  blockquote: ({ children }) => (
    <blockquote className="mb-3 border-l-2 border-border pl-3 text-secondary">
      {children}
    </blockquote>
  ),
  hr: () => <hr className="my-4 border-border" />,
  strong: ({ children }) => <strong className="font-semibold text-primary">{children}</strong>,
  a: ({ href, children }) => {
    if (!href) {
      return <span>{children}</span>
    }
    if (href.startsWith('/')) {
      return (
        <Link to={href} className="rounded bg-accent/10 px-1 text-xs font-medium text-accent no-underline hover:bg-accent/20">
          {children}
        </Link>
      )
    }
    return (
      <a
        href={href}
        target="_blank"
        rel="noreferrer"
        className="text-accent underline underline-offset-2 hover:text-accent-hover"
      >
        {children}
      </a>
    )
  },
  code: ({ className, children }) => {
    const block = className?.includes('language-')
    if (block) {
      return <code className="text-xs">{children}</code>
    }
    return (
      <code className="rounded bg-surface-hover px-1 py-0.5 font-mono text-[0.85em] text-primary">{children}</code>
    )
  },
  pre: ({ children }) => (
    <pre className="mb-3 overflow-x-auto rounded-lg border border-border bg-surface p-3 font-mono text-xs leading-relaxed text-primary">
      {children}
    </pre>
  ),
  table: ({ children }) => (
    <div className="mb-3 overflow-x-auto">
      <table className="w-full border-collapse text-xs">{children}</table>
    </div>
  ),
  th: ({ children }) => (
    <th className="border border-border bg-surface px-2 py-1.5 text-left font-medium text-primary">{children}</th>
  ),
  td: ({ children }) => <td className="border border-border px-2 py-1.5 text-primary">{children}</td>,
}

/** 通用 Markdown 渲染；HTML 不走 rehype-raw，保持转义。 */
export function Markdown({ text, className }: { text: string; className?: string }) {
  return (
    <div className={className ?? 'text-sm leading-relaxed text-primary [&>*:first-child]:mt-0 [&>*:last-child]:mb-0'}>
      <ReactMarkdown remarkPlugins={[remarkGfm]} components={components}>
        {text}
      </ReactMarkdown>
    </div>
  )
}
