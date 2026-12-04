package msbuild

import "strings"

// rewritten are the properties the .NET SDK 10.0.404's props and targets
// may set over a value the files set, each with up to three of the lines
// that assign it, in the files of that name under the SDK or its
// sdk-manifests, whose WorkloadManifest*.targets every SDK project imports
// (its Microsoft.Common.CurrentVersion.targets is MSBuild 18.9.15's): every
// property that SDK assigns, outside a Target, under no condition or one
// that does not require the property itself to be empty. Such a property
// may hang on another one, as LangVersion becomes Preview under
// EnablePreviewFeatures, on the target framework, as TargetPlatformVersion
// does under net10.0-windows, or on nothing, as OutputPath gains a \. A
// value a file sets for one of them is not literal in a project the
// toolset's targets are imported into; one the SDK only assigns before
// Directory.Build.props is refused with them, which the rule allows. The
// survey in the package doc lists them, less
// CentralPackageVersionsFileImported, which implicitProps sets where
// NuGet.props:38 does. The SDK's own names, which start
// with _, and its lists of targets, whose names end in DependsOn, are
// rewrittenName's rules.
var rewritten = []struct{ name, where string }{
	{"AccelerateBuildsInVisualStudio", "Microsoft.NET.Sdk.BlazorWebAssembly.Current.props:26, Sdk.props:23"},
	{"ActualLangName", "Microsoft.NET.Sdk.Web.ProjectSystem.targets:72"},
	{"AddAdditionalExplicitAssemblyReferences", "Microsoft.NET.Sdk.BeforeCommon.targets:180, Sdk.props:30"},
	{"AdditionalExplicitAssemblyReferences", "Microsoft.NETFramework.CurrentVersion.props:64"},
	{"AddRazorSupportForMvc", "Sdk.Server.targets:26"},
	{"AfterMicrosoftNETSdkTargets", "Microsoft.NET.Sdk.targets:1476"},
	{"AllowedOutputExtensionsInPackageBuildOutputFolder", "NuGet.Build.Tasks.Pack.targets:48"},
	{"AllowedOutputExtensionsInSymbolsPackageBuildOutputFolder", "NuGet.Build.Tasks.Pack.targets:49, NuGet.Build.Tasks.Pack.targets:50"},
	{"AlwaysIncludeCoreFrameworkInRuntimeConfig", "Microsoft.NET.Sdk.targets:38"},
	{"AlwaysUseNumericalSuffixInItemNames", "Microsoft.CSharp.CurrentVersion.targets:40, Microsoft.VisualBasic.CurrentVersion.targets:40, Microsoft.FSharp.NetSdk.targets:22"},
	{"AnalysisLevelPrefix", "Microsoft.NET.Sdk.Analyzers.targets:43"},
	{"AnalysisLevelSuffix", "Microsoft.NET.Sdk.Analyzers.targets:44"},
	{"AppendRuntimeIdentifierToOutputPath", "Microsoft.NET.Sdk.BlazorWebAssembly.Current.props:17"},
	{"AssemblyFoldersConfigFileSearchPath", "Microsoft.Common.CurrentVersion.targets:599"},
	{"AssetTargetFallback", "Microsoft.NET.Sdk.BeforeCommon.targets:184"},
	{"AvailablePlatforms", "Microsoft.Common.CurrentVersion.targets:60, Microsoft.Common.CurrentVersion.targets:61, Microsoft.NETFramework.CurrentVersion.props:117"},
	{"BaseIntermediateOutputPath", "Microsoft.Common.CurrentVersion.targets:159, Microsoft.NET.DefaultOutputPaths.targets:112, Microsoft.NET.Sdk.Publish.targets:93"},
	{"BaseOutputPath", "Microsoft.Common.CurrentVersion.targets:153, Microsoft.NET.DefaultOutputPaths.targets:103"},
	{"BaseOutputPathWasSpecified", "Microsoft.Common.CurrentVersion.targets:143"},
	{"BrotliCompressionLevel", "Microsoft.NET.Sdk.StaticWebAssets.Compression.targets:170"},
	{"BrowserWorkloadDisabled", "WorkloadManifest.targets:3"},
	{"BuildCompileAction", "Microsoft.Common.CurrentVersion.targets:1060"},
	{"BuildCompressionFormats", "Microsoft.NET.Sdk.StaticWebAssets.Compression.targets:165"},
	{"BuildGenerateSourcesAction", "Microsoft.Common.CurrentVersion.targets:1031"},
	{"BuildingProject", "Microsoft.Common.CurrentVersion.targets:1162"},
	{"BuildLinkAction", "Microsoft.Common.CurrentVersion.targets:1089"},
	{"BundledMSBuildVersion", "Microsoft.NETCoreSdk.BundledMSBuildInformation.props:13"},
	{"BundledNETCoreAppPackageVersion", "Microsoft.NETCoreSdk.BundledVersions.props:22"},
	{"BundledNETCoreAppTargetFrameworkVersion", "Microsoft.NETCoreSdk.BundledVersions.props:21"},
	{"BundledNETCorePlatformsPackageVersion", "Microsoft.NETCoreSdk.BundledVersions.props:25"},
	{"BundledNETStandardPackageVersion", "Microsoft.NETCoreSdk.BundledVersions.props:24"},
	{"BundledNETStandardTargetFrameworkVersion", "Microsoft.NETCoreSdk.BundledVersions.props:23"},
	{"BundledRuntimeIdentifierGraphFile", "Microsoft.NETCoreSdk.BundledVersions.props:26"},
	{"ClickOncePublishDir", "Microsoft.Common.CurrentVersion.targets:508, Microsoft.Common.CurrentVersion.targets:509"},
	{"CodeAnalysisRuleIds", "Microsoft.CodeAnalysis.NetAnalyzers.props:21"},
	{"CommandLineArgsForDesignTimeEvaluation", "Microsoft.CSharp.Core.targets:211, Microsoft.CSharp.Core.targets:212, Microsoft.CSharp.Core.targets:213"},
	{"CommonTargetsPath", "Microsoft.Common.targets:19"},
	{"CommonXamlResourcesDirectory", "Microsoft.Common.CurrentVersion.targets:681"},
	{"CompilerApiVersion", "Microsoft.Managed.Core.CurrentVersions.targets:3"},
	{"CompilerGeneratedFilesOutputPath", "Microsoft.Managed.Core.targets:338"},
	{"CompressionExcludePatterns", "Microsoft.NET.Sdk.StaticWebAssets.Compression.targets:122"},
	{"CompressionIncludePatterns", "Microsoft.NET.Sdk.StaticWebAssets.Compression.targets:25"},
	{"ComReferenceExecuteAsTool", "Microsoft.NETFramework.CurrentVersion.props:102, Microsoft.NETFramework.CurrentVersion.props:103"},
	{"ContainerCustomTasksFolder", "Microsoft.NET.Build.Containers.props:10"},
	{"ContainerTaskFolderName", "Microsoft.NET.Build.Containers.props:5"},
	{"ContainerTaskFramework", "Microsoft.NET.Build.Containers.props:6"},
	{"CopyConflictingTransitiveContent", "Microsoft.NET.Sdk.props:126"},
	{"CopyLocalLockFileAssemblies", "Microsoft.NET.Sdk.BlazorWebAssembly.5_0.targets:46, Microsoft.NET.Sdk.BlazorWebAssembly.6_0.targets:46"},
	{"CopyOutputSymbolsToPublishDirectory", "Microsoft.NET.Sdk.BlazorWebAssembly.Current.props:18"},
	{"CopyRazorGenerateFilesToPublishDirectory", "Sdk.Razor.CurrentVersion.targets:292, Sdk.Razor.CurrentVersion.targets:293"},
	{"CopyRefAssembliesToPublishDirectory", "Sdk.Razor.CurrentVersion.targets:295, Sdk.Razor.CurrentVersion.targets:296"},
	{"CreateHardLinksForCopyAdditionalFilesIfPossible", "Microsoft.Common.CurrentVersion.targets:4890"},
	{"CreateSymbolicLinksForCopyAdditionalFilesIfPossible", "Microsoft.Common.CurrentVersion.targets:4891"},
	{"CSharpCoreTargetsPath", "Microsoft.CSharp.CurrentVersion.targets:337, Microsoft.NET.Sdk.BeforeCommon.targets:384"},
	{"CSharpTargetsPath", "Microsoft.CSharp.targets:22, Microsoft.CSharp.targets:27"},
	{"CurrentEmsdkTarget", "WorkloadManifest.targets:17, WorkloadManifest.targets:18"},
	{"CustomAfterDirectoryBuildProps", "Sdk.props:41"},
	{"CustomCollectWatchItems", "Sdk.Razor.CurrentVersion.props:74"},
	{"DebugSymbols", "Sdk.props:31"},
	{"DebugType", "Microsoft.NET.Sdk.props:96"},
	{"DefaultExcludesInProjectFolder", "Microsoft.NET.Sdk.DefaultItems.targets:56"},
	{"DefaultImplicitPackages", "Microsoft.NET.Sdk.Common.targets:27"},
	{"DefaultItemExcludes", "Microsoft.NET.DefaultOutputPaths.targets:126, Microsoft.NET.DefaultOutputPaths.targets:127, Microsoft.NET.DefaultOutputPaths.targets:131"},
	{"DefaultLanguageSourceExtension", "Microsoft.CSharp.CurrentVersion.targets:37, Microsoft.VisualBasic.CurrentVersion.targets:37"},
	{"DefaultWebContentItemExcludes", "Sdk.StaticWebAssets.StaticAssets.ProjectSystem.props:26"},
	{"DefineConstants", "Microsoft.NET.Sdk.CSharp.props:21, Microsoft.NET.Sdk.CSharp.props:22, Microsoft.NET.Sdk.CSharp.targets:31"},
	{"DelaySign", "Microsoft.Common.CurrentVersion.targets:579, Microsoft.Common.CurrentVersion.targets:580"},
	{"DisableAutoWasmBuildApp", "Microsoft.NET.Sdk.BlazorWebAssembly.6_0.targets:73"},
	{"DisableAutoWasmPublishApp", "Microsoft.NET.Sdk.BlazorWebAssembly.6_0.targets:74"},
	{"DisableHandlePackageFileConflicts", "Microsoft.NET.Sdk.props:16"},
	{"DisableLogTaskParameter_ConvertToAbsolutePath_Path", "Microsoft.Common.props:130"},
	{"DisableLogTaskParameter_FindUnderPath_OutOfPath", "Microsoft.Common.props:131"},
	{"DisableLogTaskParameter_RemoveDuplicates_Inputs", "Microsoft.Common.props:132"},
	{"DisableLogTaskParameterItemMetadata_ConvertToAbsolutePath_AbsolutePaths", "Microsoft.Common.props:133"},
	{"DisableLogTaskParameterItemMetadata_Copy_CopiedFiles", "Microsoft.Common.props:134"},
	{"DisableLogTaskParameterItemMetadata_Copy_DestinationFiles", "Microsoft.Common.props:135"},
	{"DisableLogTaskParameterItemMetadata_Copy_SourceFiles", "Microsoft.Common.props:136"},
	{"DisableLogTaskParameterItemMetadata_FindUnderPath_Files", "Microsoft.Common.props:137"},
	{"DisableLogTaskParameterItemMetadata_FindUnderPath_InPath", "Microsoft.Common.props:138"},
	{"DisableLogTaskParameterItemMetadata_GenerateResource_FilesWritten", "Microsoft.Common.props:139"},
	{"DisableLogTaskParameterItemMetadata_Hash_ItemsToHash", "Microsoft.Common.props:140"},
	{"DisableLogTaskParameterItemMetadata_RemoveDuplicates_Filtered", "Microsoft.Common.props:141"},
	{"DisableLogTaskParameterItemMetadata_WriteLinesToFile_Lines", "Microsoft.Common.props:142"},
	{"DocumentationFile", "Microsoft.NET.Sdk.BeforeCommon.targets:312"},
	{"DotNetApiCompatTaskAssembly", "Microsoft.NET.ApiCompat.targets:14, Microsoft.NET.ApiCompat.targets:15"},
	{"DotNetSdkSupportsVSHostObjectRemoting", "Microsoft.NET.Sdk.Publish.targets:27, Microsoft.NET.Build.Containers.props:8"},
	{"EffectiveAnalysisLevel", "Microsoft.NET.Sdk.Analyzers.targets:48, Microsoft.NET.Sdk.Analyzers.targets:49, Microsoft.NET.Sdk.Analyzers.targets:50"},
	{"EffectiveTargetPlatformVersion", "Microsoft.NET.TargetFrameworkInference.targets:78, Microsoft.NET.Windows.targets:50"},
	{"EmbeddedWin32Manifest", "Microsoft.Common.CurrentVersion.targets:4171"},
	{"EmbedRazorGenerateSources", "Sdk.Razor.CurrentVersion.targets:319"},
	{"EnableDefaultCompileItems", "Sdk.props:7"},
	{"EnablePackageValidation", "Microsoft.NET.PackTool.targets:47"},
	{"EnableRazorSdkContent", "Sdk.Server.props:18"},
	{"EnableUnsafeBinaryFormatterSerialization", "Microsoft.NET.Sdk.targets:200"},
	{"EnableWebSdkImplicitPackageVersions", "Microsoft.NET.Sdk.DefaultItems.props:28"},
	{"Features", "Sdk.Razor.CurrentVersion.targets:59"},
	{"FinalDefineConstants", "Microsoft.VisualBasic.CurrentVersion.targets:139, Microsoft.VisualBasic.CurrentVersion.targets:140, Microsoft.VisualBasic.CurrentVersion.targets:141"},
	{"Framework20Dir", "Microsoft.Common.CurrentVersion.targets:1226"},
	{"Framework30Dir", "Microsoft.Common.CurrentVersion.targets:1225"},
	{"Framework35Dir", "Microsoft.Common.CurrentVersion.targets:1224"},
	{"Framework40Dir", "Microsoft.Common.CurrentVersion.targets:1223"},
	{"FrameworkPathOverride", "Microsoft.Common.CurrentVersion.targets:85, Microsoft.NET.DisableStandardFrameworkResolution.targets:22"},
	{"FSCorePackageVersion", "Microsoft.FSharp.Core.NetSdk.props:25"},
	{"FSCorePackageVersionSet", "Microsoft.FSharp.Core.NetSdk.props:24"},
	{"GenerateBindingRedirectsOutputType", "Microsoft.Common.CurrentVersion.targets:362"},
	{"GenerateClickOnceManifests", "Microsoft.Common.CurrentVersion.targets:275"},
	{"GenerateDependencyFile", "Microsoft.NET.Sdk.BlazorWebAssembly.5_0.targets:60"},
	{"GeneratedFileExtension", "Microsoft.WinFX.targets:42"},
	{"GenerateJSModuleManifest", "Sdk.props:26"},
	{"GenerateManifests", "Microsoft.NET.ClickOnce.targets:16"},
	{"GenerateRuntimeConfigurationFiles", "Microsoft.NET.Sdk.BlazorWebAssembly.5_0.targets:61, Microsoft.NET.Sdk.BlazorWebAssembly.6_0.targets:68"},
	{"GetReferenceNearestTargetFrameworkTaskSupportsTargetFrameworkPropertyParameter", "NuGet.targets:63"},
	{"GetReferenceNearestTargetFrameworkTaskSupportsTargetPlatformParameter", "NuGet.targets:61"},
	{"HasRuntimeOutput", "Microsoft.NET.Sdk.Common.targets:37"},
	{"ImplicitConfigurationDefine", "Microsoft.NET.Sdk.CSharp.targets:17, Microsoft.NET.Sdk.CSharp.targets:28, Microsoft.NET.Sdk.CSharp.targets:29"},
	{"ImportNuGetBuildTasksPackTargetsFromSdk", "Sdk.targets:50"},
	{"ImportWindowsDesktopTargets", "Sdk.props:35"},
	{"IncludeBuildOutput", "Microsoft.NET.PackTool.targets:43"},
	{"InnerBuildProperty", "Microsoft.Managed.After.targets:21"},
	{"InnerBuildPropertyValues", "Microsoft.Managed.After.targets:22"},
	{"InterceptorsPreviewNamespaces", "Microsoft.NET.Sdk.FrameworkReferenceResolution.targets:482, Microsoft.NET.Sdk.FrameworkReferenceResolution.targets:484, Microsoft.NET.Sdk.FrameworkReferenceResolution.targets:486"},
	{"IntermediateOutputPath", "Microsoft.Common.CurrentVersion.targets:162, Microsoft.NET.DefaultOutputPaths.targets:114, Microsoft.NET.DefaultOutputPaths.targets:147"},
	{"IsApplication", "Microsoft.WinFX.targets:51, Microsoft.WinFX.targets:52"},
	{"IsCrossTargetingBuild", "Microsoft.Managed.Before.targets:21, Sdk.targets:17"},
	{"IsInnerBuild", "NuGet.Build.Tasks.Pack.targets:42"},
	{"IsLibrary", "Microsoft.WinFX.targets:53, Microsoft.WinFX.targets:54"},
	{"IsRestoreTargetsFileLoaded", "NuGet.targets:39"},
	{"IsWebConfigTransformDisabled", "Microsoft.NET.Sdk.BlazorWebAssembly.5_0.targets:64"},
	{"Language", "Microsoft.CSharp.CurrentVersion.targets:38, Microsoft.VisualBasic.CurrentVersion.targets:38, Microsoft.FSharp.NetSdk.props:44"},
	{"LangVersion", "Microsoft.NET.Sdk.Common.targets:46"},
	{"MaxSupportedLangVersion", "Microsoft.CSharp.Core.targets:31"},
	{"MicrosoftBuildTasksGitAssemblyFile", "Microsoft.Build.Tasks.Git.props:4, Microsoft.Build.Tasks.Git.props:5"},
	{"MicrosoftCommonPropsHasBeenImported", "Microsoft.Common.props:98"},
	{"MicrosoftNETBuildTasksAssembly", "Microsoft.NET.Sdk.Common.targets:21"},
	{"MicrosoftNETBuildTasksDirectory", "Microsoft.NET.Sdk.Common.targets:20"},
	{"MicrosoftNETBuildTasksDirectoryRoot", "Microsoft.NET.Sdk.Common.targets:17"},
	{"MicrosoftNETBuildTasksTFM", "Microsoft.NET.Sdk.Common.targets:18"},
	{"MicrosoftNETFrameworkReferenceAssembliesLatestPackageVersion", "Microsoft.NET.Sdk.props:125"},
	{"MicrosoftNETWindowsWorkloadInstalled", "Microsoft.NET.Windows.props:22"},
	{"MinimumMSBuildVersion", "Microsoft.NETCoreSdk.BundledMSBuildInformation.props:12"},
	{"MSBuildAllProjects", "Sdk.OnRestore.targets:4, Sdk.props:4, Sdk.targets:15"},
	{"MSBuildManagedCompilerPath", "Microsoft.NETFramework.CurrentVersion.props:77"},
	{"MSBuildProjectExtensionsPath", "Sdk.props:45, Microsoft.Common.props:60, Microsoft.Common.props:61"},
	{"MSBuildWarningsAsMessages", "Microsoft.Common.CurrentVersion.targets:669"},
	{"MSBuildWebTargetsPath", "Microsoft.NET.Sdk.Web.ProjectSystem.targets:22"},
	{"MSBuildWorkerTargetsPath", "Microsoft.NET.Sdk.Worker.targets:17"},
	{"NETCoreAppMaximumVersion", "Microsoft.NETCoreSdk.BundledVersions.props:20"},
	{"NETCoreSdkPortableRuntimeIdentifier", "Microsoft.NETCoreSdk.BundledVersions.props:30"},
	{"NETCoreSdkRuntimeIdentifier", "Microsoft.NETCoreSdk.BundledVersions.props:29"},
	{"NETCoreSdkVersion", "Microsoft.NETCoreSdk.BundledVersions.props:27"},
	{"NetFrameworkPropsPath", "Microsoft.NETFramework.props:18"},
	{"NetFrameworkTargetsPath", "Microsoft.NETFramework.targets:18"},
	{"NoStdLib", "Microsoft.NET.DisableStandardFrameworkResolution.targets:26"},
	{"OutDir", "Microsoft.Common.CurrentVersion.targets:230, Microsoft.Common.CurrentVersion.targets:235"},
	{"OutputPath", "Microsoft.Common.CurrentVersion.targets:156, Microsoft.NET.DefaultOutputPaths.targets:105, Microsoft.NET.DefaultOutputPaths.targets:142"},
	{"OutputType", "Microsoft.Common.CurrentVersion.targets:167, Microsoft.Common.CurrentVersion.targets:168, Microsoft.NET.Sdk.Worker.props:15"},
	{"PackageDownloadSupported", "NuGet.targets:59"},
	{"PlatformTarget", "Microsoft.NET.RuntimeIdentifierInference.targets:171, Microsoft.NET.RuntimeIdentifierInference.targets:177, Microsoft.NET.RuntimeIdentifierInference.targets:183"},
	{"PlatformTargetAsMSBuildArchitecture", "Microsoft.Common.CurrentVersion.targets:562, Microsoft.Common.CurrentVersion.targets:563, Microsoft.Common.CurrentVersion.targets:564"},
	{"PlatformTargetAsMSBuildArchitectureExplicitlySet", "Microsoft.Common.CurrentVersion.targets:559, Microsoft.Common.CurrentVersion.targets:560"},
	{"PreserveCompilationContext", "Microsoft.NET.Sdk.BlazorWebAssembly.5_0.targets:62"},
	{"PreserveCompilationReferences", "Sdk.Razor.CurrentVersion.targets:302, Sdk.Razor.CurrentVersion.targets:373, Microsoft.NET.Sdk.BlazorWebAssembly.5_0.targets:63"},
	{"ProcessorArchitectureAsPlatform", "Microsoft.Common.CurrentVersion.targets:540"},
	{"ProjectAssetsCacheFile", "Microsoft.PackageDependencyResolution.targets:29"},
	{"ProjectAssetsFile", "Microsoft.PackageDependencyResolution.targets:24"},
	{"ProjectReferenceTargetsForBuild", "Microsoft.Common.CrossTargeting.targets:211, Microsoft.Common.CurrentVersion.targets:5214"},
	{"ProjectReferenceTargetsForClean", "Microsoft.Common.CrossTargeting.targets:212, Microsoft.Common.CurrentVersion.targets:5218"},
	{"ProjectReferenceTargetsForGetCopyToPublishDirectoryItems", "Microsoft.Managed.After.targets:49"},
	{"ProjectReferenceTargetsForPublish", "Microsoft.Managed.After.targets:47"},
	{"ProjectReferenceTargetsForRebuild", "Microsoft.Common.CrossTargeting.targets:213, Microsoft.Common.CurrentVersion.targets:5219"},
	{"PublishAot", "Microsoft.NET.PackTool.targets:90"},
	{"PublishCompressionFormats", "Microsoft.NET.Sdk.StaticWebAssets.Compression.targets:166"},
	{"PublishDepsFilePath", "Microsoft.NET.ClickOnce.targets:26"},
	{"PublishDir", "Microsoft.Common.CurrentVersion.targets:499, Microsoft.NET.ClickOnce.targets:15"},
	{"PublishDirName", "Microsoft.NET.ClickOnce.targets:14"},
	{"PublishIntermediateOutputPath", "Microsoft.NET.Sdk.Publish.targets:98"},
	{"PublishProfileImported", "Microsoft.NET.Sdk.ImportPublishProfile.targets:15, Microsoft.NET.Sdk.ImportPublishProfile.targets:28, Microsoft.NET.Sdk.Publish.targets:66"},
	{"PublishProtocol", "Microsoft.NET.Sdk.Publish.targets:80, Microsoft.NET.Sdk.Publish.targets:83"},
	{"PublishProtocolProviderTargets", "Microsoft.NET.ClickOnce.targets:18"},
	{"PublishReadyToRun", "Microsoft.NET.PackTool.targets:88"},
	{"PublishReadyToRunComposite", "Microsoft.NET.CrossGen.targets:24"},
	{"PublishReadyToRunUseCrossgen2", "Microsoft.NET.CrossGen.targets:20"},
	{"PublishRuntimeIdentifier", "Microsoft.NET.RuntimeIdentifierInference.targets:145"},
	{"PublishSelfContained", "Microsoft.NET.PackTool.targets:85"},
	{"PublishSingleFile", "Microsoft.NET.PackTool.targets:89"},
	{"PublishTrimmed", "Microsoft.NET.PackTool.targets:87"},
	{"RazorCompileToolset", "Sdk.Razor.CurrentVersion.props:51"},
	{"RazorGenerateOutputFileExtension", "Sdk.Razor.CurrentVersion.props:63"},
	{"RazorOutputPath", "Sdk.Razor.CurrentVersion.targets:312"},
	{"RazorSdkBuildTasksAssembly", "Sdk.Razor.CurrentVersion.targets:35"},
	{"RazorSdkCurrentVersionProps", "Microsoft.NET.Sdk.Razor.props:14"},
	{"RazorSdkCurrentVersionTargets", "Microsoft.NET.Sdk.Razor.props:15"},
	{"RazorUpToDateReloadFileTypes", "Sdk.Razor.CurrentVersion.props:69"},
	{"ResGenExecuteAsTool", "Microsoft.NETFramework.CurrentVersion.props:107, Microsoft.NETFramework.CurrentVersion.props:108"},
	{"ResolveAssemblyWarnOrErrorOnTargetArchitectureMismatch", "Microsoft.Common.CurrentVersion.targets:548"},
	{"ResolvedRazorCompileToolset", "Sdk.Razor.CurrentVersion.targets:346"},
	{"ResolveNuGetPackages", "Microsoft.NET.Sdk.props:100, Sdk.props:36"},
	{"RestoreAdditionalProjectFallbackFolders", "Microsoft.NET.NuGetOfflineCache.targets:24"},
	{"RestoreAdditionalProjectFallbackFoldersExcludes", "Microsoft.NET.NuGetOfflineCache.targets:22"},
	{"RestoreAdditionalProjectSources", "Microsoft.NET.NuGetOfflineCache.targets:21, Microsoft.NET.NuGetOfflineCache.targets:28, Microsoft.FSharp.NetSdk.targets:58"},
	{"RestoreBuildInParallel", "NuGet.targets:52"},
	{"RestorePackagePruningDefault", "NuGet.targets:98"},
	{"RestoreProjectStyle", "Microsoft.NET.Sdk.props:109"},
	{"RoslynCompilerType", "Microsoft.NET.Sdk.BeforeCommon.targets:340, Microsoft.NET.Sdk.BeforeCommon.targets:345, Microsoft.NET.Sdk.BeforeCommon.targets:355"},
	{"RoslynCoreAssembliesPath", "Microsoft.NET.Sdk.BeforeCommon.targets:376"},
	{"RoslynTargetsPath", "Microsoft.NET.Sdk.BeforeCommon.targets:379, Microsoft.NET.Sdk.BeforeCommon.targets:382, Microsoft.NET.Sdk.Common.targets:55"},
	{"RoslynTasksAssembly", "Microsoft.NET.Sdk.BeforeCommon.targets:380, Microsoft.NET.Sdk.BeforeCommon.targets:383, Microsoft.NET.Sdk.Common.targets:56"},
	{"RuntimeIdentifier", "Microsoft.NET.RuntimeIdentifierInference.targets:122, Microsoft.NET.RuntimeIdentifierInference.targets:158, Microsoft.NET.Sdk.BlazorWebAssembly.Current.props:16"},
	{"RuntimeIdentifiers", "Microsoft.NET.PackTool.targets:61, Microsoft.NET.RuntimeIdentifierInference.targets:154"},
	{"RunWorkingDirectory", "Microsoft.NET.Sdk.targets:1449"},
	{"SdkAnalysisLevel", "Microsoft.NETCoreSdk.BundledVersions.props:28"},
	{"SDKContainerSupportEnabled", "Microsoft.NET.Build.Containers.props:4"},
	{"SelfContained", "Microsoft.NET.PackTool.targets:86, Microsoft.NET.RuntimeIdentifierInference.targets:88, Microsoft.NET.Sdk.BlazorWebAssembly.5_0.targets:45"},
	{"ShouldBeValidatedAsExecutableReference", "Microsoft.NET.Sdk.targets:1300, Microsoft.NET.Sdk.BlazorWebAssembly.5_0.targets:67, Microsoft.NET.Sdk.BlazorWebAssembly.6_0.targets:71"},
	{"SimpleResolution", "Microsoft.FSharp.NetSdk.targets:26"},
	{"SkipCopyBuildProduct", "Sdk.props:29"},
	{"SkipImportNuGetBuildTargets", "Microsoft.NET.Sdk.Shared.targets:17, Microsoft.NET.Sdk.props:104, Sdk.props:38"},
	{"SkipImportNuGetProps", "Microsoft.NET.Sdk.Shared.targets:16, Microsoft.NET.Sdk.props:103, Sdk.props:37"},
	{"SourceControlInformationFeatureSupported", "Microsoft.Common.CrossTargeting.targets:106, Microsoft.Common.CurrentVersion.targets:806, Microsoft.SourceLink.Common.targets:12"},
	{"SourceControlManagerUrlTranslationTargets", "Microsoft.SourceLink.Bitbucket.Git.targets:13, Microsoft.SourceLink.GitHub.targets:13, Microsoft.SourceLink.AzureRepos.Git.targets:13"},
	{"SourceLinkUrlInitializerTargets", "Microsoft.SourceLink.Bitbucket.Git.targets:12, Microsoft.SourceLink.GitHub.targets:12, Microsoft.SourceLink.AzureRepos.Git.targets:12"},
	{"SourceRootMappedPathsFeatureSupported", "Microsoft.Managed.Core.targets:258, Microsoft.FSharp.NetSdk.targets:206"},
	{"StartArguments", "Microsoft.WinFX.targets:574"},
	{"StaticWebAssetBasePath", "Sdk.Server.props:25"},
	{"StaticWebAssetProjectMode", "Sdk.Server.props:24"},
	{"StaticWebAssetsAdditionalEmbeddedPublishProperties", "Microsoft.NET.Sdk.BlazorWebAssembly.Current.props:31"},
	{"StaticWebAssetsAdditionalPublishProperties", "Microsoft.NET.Sdk.BlazorWebAssembly.Current.props:30"},
	{"StaticWebAssetsGetEmbeddedPublishAssetsTargets", "Microsoft.NET.Sdk.BlazorWebAssembly.Current.props:34"},
	{"StaticWebAssetsSdkBuildTasksAssembly", "Sdk.StaticWebAssets.CurrentVersion.targets:33"},
	{"StaticWebAssetsSdkCurrentVersionProps", "Microsoft.NET.Sdk.StaticWebAssets.props:12"},
	{"StaticWebAssetsSdkCurrentVersionTargets", "Microsoft.NET.Sdk.StaticWebAssets.props:13"},
	{"SupportsDeployOnBuild", "Microsoft.NET.Sdk.Publish.targets:21"},
	{"SupportsRoslynComponentVersioning", "Microsoft.PackageDependencyResolution.targets:58"},
	{"SuppressDependenciesWhenPacking", "Microsoft.NET.PackTool.targets:134"},
	{"SuppressImplicitGitSourceLink", "Microsoft.NET.Sdk.SourceLink.props:17"},
	{"TargetDir", "Microsoft.Common.CurrentVersion.targets:321"},
	{"TargetFrameworkAsMSBuildRuntime", "Microsoft.Common.CurrentVersion.targets:555, Microsoft.Common.CurrentVersion.targets:556"},
	{"TargetFrameworkDirectory", "Microsoft.NET.DisableStandardFrameworkResolution.targets:23"},
	{"TargetFrameworkIdentifier", "Microsoft.NET.TargetFrameworkInference.targets:54"},
	{"TargetFrameworkMonikerDisplayName", "Microsoft.NET.DisableStandardFrameworkResolution.targets:18, Microsoft.NET.DisableStandardFrameworkResolution.targets:19, Microsoft.NET.DisableStandardFrameworkResolution.targets:20"},
	{"TargetFrameworkSDKToolsDirectory", "Microsoft.NETFramework.CurrentVersion.props:78"},
	{"TargetFrameworkSubset", "Microsoft.NETFramework.CurrentVersion.props:32"},
	{"TargetFrameworkVersion", "Microsoft.NET.TargetFrameworkInference.targets:55"},
	{"TargetingClr2Framework", "Microsoft.NETFramework.CurrentVersion.props:76"},
	{"TargetPlatformDisplayName", "Microsoft.NET.Sdk.targets:1497"},
	{"TargetPlatformIdentifier", "Microsoft.NET.TargetFrameworkInference.targets:84"},
	{"TargetPlatformSdkMetadataLocation", "Microsoft.Common.CurrentVersion.targets:95"},
	{"TargetPlatformSupported", "WorkloadManifest.targets:102, WorkloadManifest.targets:111"},
	{"TargetPlatformVersion", "Microsoft.NET.TargetFrameworkInference.targets:67, Microsoft.NET.TargetFrameworkInference.targets:80, Microsoft.NET.TargetFrameworkInference.targets:81"},
	{"TargetPlatformVersionSupported", "Microsoft.NET.Windows.targets:29"},
	{"TargetPlatformWinMDLocation", "Microsoft.Common.CurrentVersion.targets:98"},
	{"TargetProfile", "Microsoft.FSharp.NetSdk.targets:41, Microsoft.FSharp.NetSdk.targets:42, Microsoft.FSharp.NetSdk.targets:43"},
	{"TargetRuntime", "Microsoft.CSharp.CurrentVersion.targets:39, Microsoft.VisualBasic.CurrentVersion.targets:39, Sdk.props:32"},
	{"TargetsCurrent", "WorkloadManifest.targets:10, WorkloadManifest.targets:15"},
	{"TargetsForTfmSpecificContentInPackage", "Microsoft.NET.PackProjectTool.props:19, Microsoft.NET.PackTool.targets:118, Microsoft.NET.Sdk.StaticWebAssets.5_0.targets:105"},
	{"TargetsNet6", "WorkloadManifest.targets:22"},
	{"TargetsNet7", "WorkloadManifest.targets:21"},
	{"TargetsNet8", "WorkloadManifest.targets:20"},
	{"TargetsNet9", "WorkloadManifest.targets:19"},
	{"TargetUrl", "Microsoft.WinFX.targets:571"},
	{"ToolDepsJsonGeneratorProject", "Microsoft.NET.Sdk.props:140"},
	{"TrackFileWritesShareableOutsideOfProjectDirectory", "Microsoft.NET.DefaultOutputPaths.targets:58"},
	{"UnsupportedTargetFrameworkVersion", "Microsoft.NET.SupportedTargetFrameworks.props:45"},
	{"UpToDateReloadFileTypes", "Microsoft.NET.Sdk.Razor.DesignTime.targets:20"},
	{"UseMonoRuntime", "Sdk.props:18"},
	{"UseOSWinMdReferences", "Microsoft.NET.TargetFrameworkInference.targets:217"},
	{"UseRazorSourceGenerator", "Sdk.Razor.CurrentVersion.targets:108, Sdk.Razor.CurrentVersion.targets:115"},
	{"UseStaticWebAssetsV2", "Sdk.StaticWebAssets.CurrentVersion.targets:142"},
	{"UsingBlazorAOTWorkloadManifest", "WorkloadManifest.targets:91"},
	{"UsingBrowserRuntimeWorkload", "WorkloadManifest.targets:66, WorkloadManifest.targets:67, WorkloadManifest.targets:68"},
	{"UsingMicrosoftNETSdk", "Sdk.props:31"},
	{"UsingMicrosoftNETSdkBlazorWebAssembly", "Sdk.props:14"},
	{"UsingMicrosoftNETSdkPublish", "Sdk.props:15"},
	{"UsingMicrosoftNETSdkRazor", "Sdk.Razor.CurrentVersion.props:21"},
	{"UsingMicrosoftNETSdkStaticWebAssets", "Sdk.StaticWebAssets.CurrentVersion.props:19"},
	{"UsingMicrosoftNETSdkWeb", "Sdk.Server.props:17"},
	{"UsingMicrosoftNETSdkWebAssembly", "Sdk.props:14"},
	{"UsingMicrosoftNETSdkWebProjectSystem", "Sdk.props:15"},
	{"UsingMicrosoftNETSdkWorker", "Sdk.props:17"},
	{"UsingMobileWorkload", "WorkloadManifest.targets:82"},
	{"UsingNETSdkDefaults", "Sdk.props:39"},
	{"ValueTupleImplicitPackageVersion", "Microsoft.FSharp.NetSdk.props:106"},
	{"VisualBasicCoreTargetsPath", "Microsoft.VisualBasic.CurrentVersion.targets:336, Microsoft.NET.Sdk.BeforeCommon.targets:385"},
	{"VisualBasicTargetsPath", "Microsoft.VisualBasic.targets:22, Microsoft.VisualBasic.targets:27"},
	{"WarningsAsErrors", "Microsoft.NET.Sdk.CSharp.props:18, Microsoft.NET.Sdk.CSharp.targets:45, Microsoft.NET.Sdk.VisualBasic.props:23"},
	{"WarningsNotAsErrors", "Microsoft.CodeAnalysis.NetAnalyzers.props:23"},
	{"WasiNativeWorkload", "WorkloadManifest.Wasi.targets:7"},
	{"WasiNativeWorkloadAvailable", "WorkloadManifest.Wasi.targets:4, WorkloadManifest.Wasi.targets:5, WorkloadManifest.Wasi.targets:6"},
	{"WasmAgentTargetFrameworkV10", "TargetFrameworks.props:7"},
	{"WasmFingerprintDotnetJs", "Microsoft.NET.Sdk.BlazorWebAssembly.6_0.targets:63, Microsoft.NET.Sdk.BlazorWebAssembly.6_0.targets:64"},
	{"WasmGenerateAppBundle", "WorkloadManifest.targets:90"},
	{"WasmNativeWorkload", "WorkloadManifest.targets:23, WorkloadManifest.targets:42"},
	{"WasmNativeWorkloadAvailable", "WorkloadManifest.targets:36, WorkloadManifest.targets:37, WorkloadManifest.targets:38"},
	{"WorkloadDisabledWithReason", "WorkloadManifest.targets:8"},
}

// rewrittenName is the row of rewritten for the property name, or, for a
// name of the toolset's own, starting with _, or a list of targets, ending
// in DependsOn, which the targets extend, where they set it; "" for a
// property the targets leave as the files set it.
func rewrittenName(name string) string {
	l := lower(name)
	for _, r := range rewritten {
		if lower(r.name) == l {
			return r.where
		}
	}
	switch {
	case strings.HasPrefix(l, "_"):
		return "the toolset's targets set many names that start with _"
	case strings.HasSuffix(l, "dependson"):
		return "the toolset's targets extend each list of targets that ends in DependsOn"
	}
	return ""
}

// filledNames are filled in lower case, as MSBuild compares the names of
// properties.
var filledNames = lowerSet(filled)

// lowerSet is names in lower case, as a set.
func lowerSet(names []string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[lower(n)] = true
	}
	return out
}

// rewrittenValue is why the toolset's targets may set v again, or "": v
// names a rewritten property, or v is empty and names a property they
// fill where it is empty.
func rewrittenValue(v *pval) string {
	if where := rewrittenName(v.name); where != "" {
		return "the toolset's targets set $(" + v.name + ") again: " + where
	}
	if v.text == "" && filledNames[lower(v.name)] {
		return "the toolset's props and targets fill $(" + v.name + ") where a file leaves it empty"
	}
	return ""
}

// rewrite marks the value of each rewritten property the files have set
// not literal, as the toolset's targets set it again, and so each empty
// value the toolset fills.
func (p *project) rewrite() {
	for _, v := range p.props {
		v.why = first(v.why, rewrittenValue(v))
	}
}
