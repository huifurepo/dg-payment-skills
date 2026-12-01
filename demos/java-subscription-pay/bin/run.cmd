@echo off
setlocal
set "DEMO_JAR=%~dp0..\java-subscription-pay-1.0.0.jar"
if not exist "%DEMO_JAR%" set "DEMO_JAR=%~dp0..\target\java-subscription-pay-1.0.0.jar"
set "DEMO_JAVA=java"
if defined JAVA_HOME set "DEMO_JAVA=%JAVA_HOME%\bin\java.exe"
"%DEMO_JAVA%" -jar "%DEMO_JAR%" %*
exit /b %errorlevel%
