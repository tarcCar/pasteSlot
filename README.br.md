<p align="center">
  <img src="internal/ui/pasteslot.png" alt="Ícone do PasteSlot" width="96">
</p>
<h1 align="center">PasteSlot</h1>
<p align="center">Dez espaços para guardar textos e colar com um atalho.</p>
<p align="center">
  <a href="README.md">English</a> |
  <a href="README.br.md">Português (Brasil)</a>
</p>

## Demonstração rápida

[![O seletor do PasteSlot aberto sobre o Chrome](docs/demo-preview.jpg)](docs/example.mp4)

[Assista à demonstração do PasteSlot (MP4)](docs/example.mp4)

---

## Instalação

No Windows x64, instale o Git e o Go 1.24 ou mais recente. Na raiz do
repositório, execute o comando abaixo no PowerShell para gerar o ZIP portátil.

```powershell
./packaging/windows/build.ps1
```

## Aplicativo desktop

Extraia `dist/PasteSlot-<version>-windows-amd64.zip` em uma pasta na qual
você tenha permissão para gravar e execute `pasteslot.exe`. O ZIP inclui
instruções de instalação e remoção, além dos avisos de terceiros.
Confira as [instruções do pacote](packaging/windows/README.txt).

| Plataforma | Situação |
| --- | --- |
| Windows x64 | Pacote portátil gerado a partir do código-fonte. Os testes de aceitação nativos ainda estão em andamento. |
| macOS | [Adaptador experimental](docs/MACOS_FEASIBILITY.md) |
| Linux | [Adaptador X11 experimental e estudo de viabilidade do Wayland](docs/LINUX_FEASIBILITY.md) |

## Como usar o PasteSlot

O PasteSlot vem com dez espaços vazios para guardar textos como endereços de
e-mail, comandos e modelos de mensagem.

1. Clique com o botão direito no ícone do PasteSlot na bandeja do Windows e abra **Settings** (Configurações). Se o ícone estiver oculto, abra a lista de ícones ocultos. Você também pode usar o botão **Settings** na janela do PasteSlot.
2. Na seção **Slots**, selecione **Slot 1**. Dê um nome ao espaço, como `Saudação`, digite ou cole `Olá! Tudo bem?` no campo **Text** e mantenha a tecla rápida **1**.
3. Clique em **Save settings**. Assim que as alterações forem salvas, feche as configurações.
4. Abra o Bloco de Notas ou outro aplicativo e clique no campo onde quer inserir o texto.
5. Pressione **Ctrl+Shift+V** para abrir o seletor. Pressione **1**, clique em **Saudação** ou use as setas e **Enter**. Pressione **Esc** para fechar sem colar.

Para guardar um texto que já está em outro aplicativo, copie-o e cole-o no
campo **Text** de um espaço nas configurações. O atalho **Ctrl+Shift+C** para
salvar texto selecionado está disponível apenas na compilação de testes de aceitação.

As teclas rápidas padrão são **1–9** e **0**. Altere-as em **Slots** ou
troque o atalho global de colagem em **Shortcuts**. Em **Preferences**, você
pode mudar o tema e ativar **Start on Login** para iniciar o PasteSlot ao
entrar no Windows. Use **Quit** no menu da bandeja para encerrar o app.
Desative **Start on Login** antes de mover ou remover o executável.

## Documentação

- Textos curtos de uma linha são digitados diretamente, sem alterar a área de transferência. Textos mais longos ou com quebras de linha ou tabulações usam a área de transferência. O PasteSlot cancela a colagem se houver formatos que ele não consegue preservar.
- Os textos e as configurações ficam em `%APPDATA%\PasteSlot\config.json`. O arquivo contém texto simples, sem criptografia, e permanece no computador após a remoção do app. O PasteSlot funciona sem histórico da área de transferência, conta, telemetria ou acesso à rede. Para saber como configurar ou recuperar seus dados, consulte o [guia do usuário](docs/USER_GUIDE.md).
- A digitação direta foi verificada no Bloco de Notas e na barra de endereços do Chrome. A restauração da área de transferência, a validação em outros aplicativos e a aceitação completa no Windows ainda têm testes pendentes. Veja o [registro de testes no Windows](docs/TASKS.md#windows-direct-typing--2026-12-18).

## Desenvolvimento

O PasteSlot usa Go 1.24 ou mais recente. A versão do GOUI está fixada em v0.8.2
no `go.mod`. Para executar o app em desenvolvimento, use o PowerShell no Windows.

```powershell
$env:CGO_ENABLED = '0'
go run ./cmd/pasteslot
```

Use os comandos abaixo para compilar o executável gráfico ou testar o pacote portátil.

```powershell
$env:CGO_ENABLED = '0'
go build -trimpath -ldflags="-s -w -H=windowsgui" -o pasteslot.exe ./cmd/pasteslot
./packaging/windows/test.ps1
```

O script de empacotamento lê a versão de `packaging/windows/VERSION`, inclui
o commit e a data e hora da compilação em UTC e valida os recursos de versão
do executável. Use `-OutputDirectory <path>` para escolher outro destino.
O script preserva arquivos ZIP existentes. Execute `./pasteslot.exe -version`
na pasta do executável para conferir os dados da compilação.

Para testar a captura de texto selecionado, gere o executável de aceitação e
siga os [critérios de aceitação no Windows](docs/SPEC.md#8-acceptance-criteria).

```powershell
$env:CGO_ENABLED = '0'
go build -tags=pasteslot_save_acceptance -trimpath -ldflags="-s -w -H=windowsgui" -o pasteslot-acceptance.exe ./cmd/pasteslot
```

### Recursos de ícone e versão

Para gerar o ícone novamente, execute `go run icon_gen.go` em
`packaging/windows`. Depois de alterar o ícone ou `packaging/windows/VERSION`,
execute `./packaging/windows/generate-resource.ps1` na raiz do repositório.
Esse processo exige o GNU `windres` do MinGW-w64 e seu pré-processador C no
PATH. A compilação padrão usa os recursos que já estão no repositório. Inclua
o ICO atualizado e `cmd/pasteslot/resource_windows_amd64.syso` no mesmo commit.

Veja a [arquitetura](docs/ARCHITECTURE.md), o [guia de código](docs/CodeGuide.md)
e a [lista de tarefas](docs/TASKS.md) para mais detalhes de implementação.
