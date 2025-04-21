require 'gack'
require 'erubi'


class FlounderGmi < Gack::Application
index =  <<-GMI
# flounder
=> https://flounder.online View on HTTPS
=> https://flounder.online
<% user_files.each do |file| %>
file["author"]
file["created"]
<% end %>
GMI

  # index
  route '/' do
    # TODO some sort of helpers here
    b = binding
    user_files = []
    b.local_variable_set(:user_files, user_files)
    ERB.new(index).result(b)
  end

  # Render user
  route '*' do
  path = "index"
  authorid = 1
  db.get_first_value("select content from file where name = ? and authorid = ?", [path, authorid])
  end 

end
