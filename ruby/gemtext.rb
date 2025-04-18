require 'cgi'
require 'uri'
require 'stringio'

ALLOWED_SCHEMES = ['http', 'https', 'gemini', 'mailto']

def gemtext_to_html(input)
  reader = input.is_a?(String) ? StringIO.new(input) : input
  output = StringIO.new
  preformatted = list = false
  block_level = 0

  reader.each_line do |line|
    line = line.chomp
    if list && !line.start_with?('* ')
      output.puts('</ul>')
      list = false
    end
    
    brackets = count_prefix(line, '>')
    (brackets - block_level).times { output.puts('<blockquote>') }
    (block_level - brackets).times { output.puts('</blockquote>') }
    block_level = brackets
    line = line[block_level..] if block_level > 0

    case
    when line.start_with?('```')
      alt = line[3..]
      output.puts(preformatted && alt == '' ? '</pre>' : alt != '' ? "<pre title='#{CGI.escape_html(alt)}'>\n" : '<pre>')
      preformatted = !preformatted
    when preformatted
      output.puts(CGI.escape_html(line))
    when line.start_with?('* ')
      output.puts('<ul>') unless list
      list = true
      output.printf("<li>%s</li>\n", CGI.escape_html(line[2..]))
    when line.start_with?('#')
      hl = [count_prefix(line, '#'), 3].min
      output.printf("<h%d>%s</h%d>\n", hl, CGI.escape_html(line[hl..].strip), hl)
    when line.start_with?('=>')
      line = line.sub(/^=>/, '').strip
      fields = line.split(/\s+/)
      next if fields.empty?
      
      link = fields[0]
      text = fields.length > 1 ? line.sub(link, '').strip : link
      
      begin
        uri = URI.parse(link)
        html = ALLOWED_SCHEMES.include?(uri.scheme) ? 
          "<p><a href=#{CGI.escape_html(link).inspect}>#{CGI.escape_html(text)}</a></p>\n" : 
          "<p>#{CGI.escape_html(line)}</p>\n"
        output.print(html)
      rescue URI::InvalidURIError
        output.printf("<p>%s</p>\n", CGI.escape_html(line))
      end
    when line == ''
      output.puts('<br />')
    else
      output.printf("<p>%s</p>\n", CGI.escape_html(line.start_with?('>') ? line[1..] : line))
    end
  end

  block_level.times { output.puts('</blockquote>') }
  output.puts('</ul>') if list
  output.puts('</pre>') if preformatted
  output.string
end

def count_prefix(str, char)
  str.each_char.with_index { |c, i| return i unless c == char }
  str.length
end