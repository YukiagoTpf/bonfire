!define BONFIRE_PROTOCOL_KEY "Software\Classes\bonfire"
!define BONFIRE_PROTOCOL_COMMAND '$\"$INSTDIR\${APP_EXECUTABLE_FILENAME}$\" $\"%1$\"'

!macro customInstall
  ReadRegStr $0 HKCU "${BONFIRE_PROTOCOL_KEY}\shell\open\command" ""
  StrCmp $0 "" 0 bonfireProtocolRegistered
  WriteRegStr HKCU "${BONFIRE_PROTOCOL_KEY}" "" "URL:Bonfire"
  WriteRegStr HKCU "${BONFIRE_PROTOCOL_KEY}" "URL Protocol" ""
  WriteRegStr HKCU "${BONFIRE_PROTOCOL_KEY}\shell\open\command" "" "${BONFIRE_PROTOCOL_COMMAND}"
  bonfireProtocolRegistered:
!macroend

!macro customUnInstall
  ReadRegStr $0 HKCU "${BONFIRE_PROTOCOL_KEY}\shell\open\command" ""
  StrCmp $0 "${BONFIRE_PROTOCOL_COMMAND}" 0 bonfireProtocolPreserved
  DeleteRegKey HKCU "${BONFIRE_PROTOCOL_KEY}"
  bonfireProtocolPreserved:
!macroend
