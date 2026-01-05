// export_contract_addresses.go - Optimized version, close to working single-threaded one
package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"log"
	"os"
	"sync"

	"git.ngx.fi/c0mm4nd/tronetl/tron"
)

type ExportContractAddressesOptions struct {
	ProviderURI     string
	StartBlock      uint64
	EndBlock        uint64
	StartTimestamp  uint64
	EndTimestamp    uint64
	contractsOutput io.Writer
}

func ExportContractAddresses(options *ExportContractAddressesOptions) {
	exportContractAddresses(options, 1)
}

func ExportContractAddressesWithWorkers(options *ExportContractAddressesOptions, workerCount uint) {
	exportContractAddresses(options, int(workerCount))
}

func exportContractAddresses(options *ExportContractAddressesOptions, workers int) {
	cli := tron.NewTronClient(options.ProviderURI)

	var end uint64
	if options.EndBlock == 0 {
		latestBlock := cli.GetJSONBlockByNumberWithTxIDs(nil)
		if latestBlock == nil || latestBlock.Number == nil {
			log.Fatal("failed to get latest block")
		}
		end = uint64(*latestBlock.Number)
	} else {
		end = options.EndBlock
	}

	start := options.StartBlock
	if start > end {
		fmt.Fprintf(os.Stderr, "start block > end block\n")
		return
	}

	writer := csv.NewWriter(options.contractsOutput)
	defer writer.Flush()

	writer.Write([]string{"block_number", "transaction_id", "contract_address", "type"})

	unique := make(map[string]bool)
	var mu sync.Mutex

	rowCh := make(chan []string, workers*1000)

	var writeWG sync.WaitGroup
	writeWG.Add(1)
	go func() {
		defer writeWG.Done()
		for row := range rowCh {
			writer.Write(row)
		}
	}()

	workerFunc := func(workerID int) {
		for b := start + uint64(workerID); b <= end; b += uint64(workers) {
			txInfos := cli.GetTxInfosByNumber(b)
			if txInfos == nil {
				continue
			}

			var localRows [][]string
			for _, txInfo := range txInfos {
				txHash := txInfo.ID

				if len(txInfo.ContractAddress) > 0 {
					addr := tron.EnsureTAddr(txInfo.ContractAddress)
					mu.Lock()
					if !unique[addr] {
						unique[addr] = true
						localRows = append(localRows, []string{
							fmt.Sprintf("%d", b),
							txHash,
							addr,
							"external",
						})
					}
					mu.Unlock()
				}

				for _, internalTx := range txInfo.InternalTransactions {
					if internalTx.Note == "create" && len(internalTx.TransferToAddress) > 0 {
						newAddr := tron.EnsureTAddr(internalTx.TransferToAddress)
						mu.Lock()
						if !unique[newAddr] {
							unique[newAddr] = true
							localRows = append(localRows, []string{
								fmt.Sprintf("%d", b),
								txHash,
								newAddr,
								"internal",
							})
						}
						mu.Unlock()
					}
				}
			}

			for _, row := range localRows {
				rowCh <- row
			}
		}
	}

	var workerWG sync.WaitGroup
	for w := 0; w < workers; w++ {
		workerWG.Add(1)
		go func(id int) {
			defer workerWG.Done()
			workerFunc(id)
		}(w)
	}

	workerWG.Wait()
	close(rowCh)
	writeWG.Wait()

	fmt.Printf("Finished exporting contract addresses from block %d to %d. Unique contracts: %d\n", start, end, len(unique))
}
