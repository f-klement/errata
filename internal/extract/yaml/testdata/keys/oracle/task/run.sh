# The go-task oracle: in alpine:3.22, sh run.sh beside the Taskfile.yml here
# writes go-task.txt: the tasks go-task lists, the vars a task sees, and which
# names it runs a task by.
set -u
wget -qO- https://github.com/go-task/task/releases/download/v3.45.5/task_linux_amd64.tar.gz | tar xz task
./task --version
echo "== list"; ./task --list-all --json 2>&1 | tr -d '\n' | head -c 2000; echo
echo "== show"; ./task show 2>&1
for t in True true 0x10 16 '~' '' 1e3 1000; do echo "== task [$t]"; ./task "$t" 2>&1 | head -3; done
