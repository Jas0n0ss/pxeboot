package main

import (
	"fmt"

	"github.com/jas0n0ss/pxeboot/internal/winimport"
	"github.com/spf13/cobra"
)

func importCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Import boot payloads from vendor ISOs",
	}
	cmd.AddCommand(importWindowsCmd())
	return cmd
}

func importWindowsCmd() *cobra.Command {
	var isoPath, slug, assetsDir string
	cmd := &cobra.Command{
		Use:   "windows",
		Short: "Extract bootmgr/BCD/boot.sdi/boot.wim from a Windows ISO into assets/",
		Long: `Extract the four files wimboot needs from a Windows ISO.

The official ISO is the only supported source: Microsoft does not publish
PXE-ready boot files, so download the ISO once and let this command slice
out the stage-2 payload.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if isoPath == "" {
				return fmt.Errorf("--iso is required")
			}
			if slug == "" {
				slug = "windows-11"
			}
			if err := winimport.Run(isoPath, assetsDir, slug, func(f string, a ...any) {
				fmt.Printf(f+"\n", a...)
			}); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Enable the entry: set enabled: true under entries, or flip it in the console.\n")
			fmt.Fprintf(cmd.OutOrStdout(), "Boot path: wimboot -> %s/windows/%s/sources/boot.wim\n", assetsDir, slug)
			return nil
		},
	}
	cmd.Flags().StringVar(&isoPath, "iso", "", "path to the Windows ISO")
	cmd.Flags().StringVar(&slug, "slug", "windows-11", "catalog slug to import into")
	cmd.Flags().StringVar(&assetsDir, "assets", "assets", "assets directory")
	return cmd
}
