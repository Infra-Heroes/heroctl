Output demo.mp4
Output demo.gif

Set Shell "bash"
Set FontSize 18
Set Width 1280
Set Height 720
Set Padding 24
Set Theme "Dracula"
Set TypingSpeed 45ms
Set WindowBar Colorful

Hide
Type "export PATH=/opt/homebrew/bin:$PATH PS1='$ ' BUILDKIT_PROGRESS=quiet && cd hello-heroes && clear"
Enter
Show

Type "# heroctl: deploy an app to its own MicroVM in Germany"
Enter
Sleep 1s
Type "heroctl version"
Enter
Sleep 1.5s
Type "heroctl init --lang go"
Enter
Sleep 2.5s
Type "cat hero.toml"
Enter
Sleep 3s
Type "clear && heroctl deploy --project playground --yes"
Enter
Wait+Screen@180s /URL: https/
Sleep 3s
Type "curl https://hello-heroes.heroapp.run"
Enter
Sleep 3s
Type "heroctl deployments delete hello-heroes --project playground"
Enter
Sleep 4s
