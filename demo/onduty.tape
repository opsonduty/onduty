# onduty on the nginx-crashed bench scenario. Render with demo/record.sh,
# which starts the container this tape attaches to (onduty-demo).
Output demo/onduty.gif

Require docker

Set Shell bash
Set FontSize 14
Set Width 1400
Set Height 640
Set Padding 20
Set Theme "Catppuccin Mocha"
Set TypingSpeed 45ms

# Attach to the broken box off camera, with a plain root prompt.
Hide
Type "docker exec -it -e PS1='root@web1:~# ' onduty-demo bash --norc --noprofile"
Enter
Sleep 1s
Ctrl+L
Show

Sleep 500ms
Type "onduty diagnose --no-llm"
Sleep 400ms
Enter
# Even --no-llm takes ~5s: it samples CPU and disk growth. Then time to read.
Sleep 12s

# Follow next step 1 from the report.
Type "nginx -t"
Enter
Sleep 4s
