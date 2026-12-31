; The app goes to the tray when its window is closed, and as administrator
; it is out of reach of the installer: it quits when told to by itself.
!macro quitDeckHub
  IfFileExists "$INSTDIR\deck-hub.exe" 0 +2
    ExecWait '"$INSTDIR\deck-hub.exe" --quit'
!macroend
!macro NSIS_HOOK_PREINSTALL
  !insertmacro quitDeckHub
!macroend
!macro NSIS_HOOK_PREUNINSTALL
  !insertmacro quitDeckHub
!macroend
; The entries that start the app at login are its own: the uninstaller does
; not know them. Left behind, the task would run whatever is put in the
; app's place. Removing it asks for approval.
!macro NSIS_HOOK_POSTUNINSTALL
  ${If} $UpdateMode <> 1
    DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "Deck Hub"
    nsExec::Exec '"$SYSDIR\schtasks.exe" /Query /TN "Deck Hub"'
    Pop $0
    ${If} $0 == "0"
      ExecShellWait "runas" "$SYSDIR\schtasks.exe" '/Delete /TN "Deck Hub" /F' SW_HIDE
    ${EndIf}
  ${EndIf}
!macroend
