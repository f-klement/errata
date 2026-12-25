#
# Module manifest for module 'Tools'
#
@{

# Script module or binary module file associated with this manifest.
RootModule = 'Tools.psm1'

# Version number of this module.
ModuleVersion = '2.4.1'

# Supported PSEditions
CompatiblePSEditions = @('Desktop', 'Core')

# ID used to uniquely identify this module
GUID = '9f0c2d4e-7a1b-4c3d-8e5f-6a7b8c9d0e1f'

Author = 'Example Maintainers'
CompanyName = 'Example'
Copyright = '(c) Example Maintainers. All rights reserved.'

Description = @'
Helpers for building and publishing the "Tools" packages.
They run on Windows PowerShell and on PowerShell 7.
'@

# Minimum version of the PowerShell engine required by this module
PowerShellVersion = '5.1'

# Modules that must be imported into the global environment prior to importing this module
RequiredModules = @(
    'PSReadLine'
    @{ ModuleName = 'Pester'; ModuleVersion = '5.5.0' }
    @{ ModuleName = 'PSScriptAnalyzer'; RequiredVersion = '1.22.0' }
    @{ ModuleName = 'platyPS'; ModuleVersion = '0.14.0'; MaximumVersion = '0.14.99' }
)

FunctionsToExport = 'Get-Tool', 'Install-Tool', 'Publish-Tool'
CmdletsToExport = @()
VariablesToExport = @()
AliasesToExport = @()

PrivateData = @{
    PSData = @{
        Tags = @('build', 'release', "ci`tcd")
        LicenseUri = 'https://example.org/tools/license'
        ProjectUri = 'https://example.org/tools'
        ReleaseNotes = "See CHANGELOG.md for the changes in 2.4.1."
        Prerelease = 'beta2'
    } # End of PSData hashtable
} # End of PrivateData hashtable

<#
HelpInfoURI = 'https://example.org/tools/help'
#>
}
