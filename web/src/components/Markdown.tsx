import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'

const safeURL = (url: string) => (/^(https?:|mailto:)/i.test(url) ? url : '')

// Markdown renders user notes: raw HTML shows as text, images are not loaded and only
// http(s) and mailto links are kept.
export function Markdown({ children }: { children: string }) {
  return (
    <div className="cm-md">
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        disallowedElements={['img']}
        unwrapDisallowed
        urlTransform={safeURL}
        components={{
          a: ({ node: _node, ...props }) => <a {...props} target="_blank" rel="noopener noreferrer" />,
        }}
      >
        {children}
      </ReactMarkdown>
    </div>
  )
}
