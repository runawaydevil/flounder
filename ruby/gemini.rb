require 'gack'
require 'erubi'

# this code is mega bad

class FlounderGmi < Gack::Application
db = SQLite3::Database.new "flounder.db"
db.results_as_hash = true
host = "localhost:6566"
index =  <<-GMI
# flounder
Flounder is a small web platform cross-hosted on HTTP and Gemini.
=> https://flounder.online View on HTTPS
<% user_files.each do |file| %>
=> <%=file["author_name"]%>.#{host}/<%=file["name"]%> <%=file["name"]%> <%=file["author_name"]%> <%=file["updated"].split(" ")[0]%>
<% end %>
GMI

  route /.*/ do |request|
    # library I'm using doesnt have a lot of helpers
    rhost = request.request.chomp.gsub('gemini://', '').split('?')[0].delete_suffix("/")
    if rhost == host then
      b = binding
      user_files = db.execute "select username as author_name, max(file.updated) as updated, file.name from file left join user on file.authorid = user.id"
      b.local_variable_set(:user_files, user_files)
      resp = ERB.new(index).result(b)
    else
      user = rhost.split(".")[0]
      location = request.location.delete_prefix("/")
      resp = db.get_first_value("select content from file join user on user.id = file.authorid where name = ? and username = ?", [location, user])
    end
    resp
  end 

end
